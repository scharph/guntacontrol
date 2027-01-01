package api

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
	"guntacontrol/internal/loxone"
	"guntacontrol/internal/service"
	"guntacontrol/internal/store"
)

type fakeSource []boiler.Value

func (f fakeSource) Poll(context.Context) ([]boiler.Value, error) { return f, nil }

type fakeSettings struct {
	hide        []string
	unconnected bool
	legacy      bool
}

func (fakeSettings) AllowWrite() bool               { return false }
func (fakeSettings) ReadOnly() bool                 { return true }
func (fakeSettings) SetReadOnly(bool) error         { return nil }
func (fakeSettings) OverviewCircuits() []int        { return nil }
func (fakeSettings) OverviewHideCircuits() []int    { return nil }
func (f fakeSettings) LoxoneHide() ([]string, bool) { return f.hide, f.unconnected }
func (fakeSettings) LoxoneMaxAge() time.Duration    { return time.Hour }
func (f fakeSettings) LoxoneLegacyKeys() bool       { return f.legacy }

type doneSink chan struct{}

func (d doneSink) Add(time.Time, []boiler.Value) { close(d) }

// loxoneServer returns a Server whose poller holds one snapshot of vals.
func loxoneServer(t *testing.T, vals ...boiler.Value) *Server {
	t.Helper()
	p := service.NewPoller(fakeSource(vals), time.Hour)
	done := make(doneSink)
	p.AddSink(done)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go p.Run(ctx)
	<-done
	return NewServer(p, nil, nil, nil, nil, nil, fakeSettings{})
}

// counterServer is loxoneServer (issueChannels plus extra) with an in-memory history
// that ran the burner for one minute at 50 % (10 kW) on top of the given start values.
func counterServer(t *testing.T, extra ...boiler.Value) *Server {
	t.Helper()
	s := loxoneServer(t, append(issueChannels(), extra...)...)
	h := store.NewHistory(nil, time.Minute, 48*time.Hour,
		store.PelletModel{NominalKW: 20, Efficiency: 0.8, KWhPerKg: 5},
		store.Totals{HeatKWh: 1234.5, PelletsKg: 100, Starts: 7, RuntimeHours: 10}, false)
	t0 := time.Now().Add(-time.Hour)
	for i, pct := range []float64{0, 50, 0} {
		h.Add(t0.Add(time.Duration(i)*time.Minute), []boiler.Value{{Name: "Leistung", Value: pct}})
	}
	s.history = h
	return s
}

// counterLines are the expected counter values: 1234.5 + 0.1667 kWh, 100 + 0.0417 kg,
// 7 + 1 starts, 10 + 1/60 h.
var counterLines = []string{"WaermeGesamt=1234.7", "PelletsGesamt=100", "StartsGesamt=8", "LaufzeitGesamt=10.02"}

func issueChannels() []boiler.Value {
	return []boiler.Value{
		{Name: "Betrieb", Value: "REGELUNG"},
		{Name: "Programm", Value: "NORMAL"},
		{Name: "ProgammHK4", Value: "HEIZEN"},
		{Name: "ProgammHK0", Value: float64(0)},
		{Name: "Betriebszeit", Value: float64(1234)},
		{Name: "Außentemperatur", Value: 18.4},
	}
}

func get(t *testing.T, h http.HandlerFunc, url string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, url, nil))
	return rec
}

func TestLoxoneStatusCodes(t *testing.T) {
	s := loxoneServer(t, issueChannels()...)
	rec := get(t, s.handleLoxoneStatus, "/loxone/status")
	lines := strings.Split(strings.TrimSuffix(rec.Body.String(), "\n"), "\n")
	count := map[string]int{}
	keys := map[string]int{}
	for _, l := range lines {
		count[l]++
		keys[strings.SplitN(l, "=", 2)[0]]++
	}
	for _, want := range []string{
		"online=1", "readonly=1",
		"Betrieb=REGELUNG", "Programm=NORMAL", "ProgammHK4=HEIZEN", "ProgammHK0=0",
		"Betriebszeit=1234", "Aussentemperatur=18.4",
		"BetriebCode=3", "ProgrammCode=1", "ProgrammHK4=HEIZEN", "ProgrammHK4Code=2",
		"ProgrammHK0=0", "ProgrammHK0Code=0",
	} {
		if count[want] != 1 {
			t.Errorf("status has %q %d times, want once:\n%s", want, count[want], rec.Body.String())
		}
	}
	if _, ok := keys["updated"]; !ok {
		t.Error("status lacks updated=")
	}
	if count["age=0"]+count["age=1"] != 1 {
		t.Errorf("status lacks a fresh age=:\n%s", rec.Body.String())
	}
	for k, n := range keys {
		if n > 1 {
			t.Errorf("key %s emitted %d times", k, n)
		}
	}
	if len(keys) != 16 {
		t.Errorf("got %d keys, want 16 (4 meta + 6 channels + 2 aliases + 4 codes):\n%s", len(keys), rec.Body.String())
	}
}

func TestLoxoneGetCodes(t *testing.T) {
	var logBuf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prev) })

	s := loxoneServer(t, append(issueChannels(), boiler.Value{Name: "ProgrammHK2", Value: "PARTY"})...)
	for name, want := range map[string]string{
		"Betrieb":         "REGELUNG",
		"progammhk4":      "HEIZEN",
		"Außentemperatur": "18.4",
		"Betriebszeit":    "1234",
		"ProgrammHK4":     "HEIZEN",
		"programmhk0":     "0",
		"BETRIEBCODE":     "3",
		"programmcode":    "1",
		"ProgrammHK4Code": "2",
		"ProgrammHK0Code": "0",
		"ProgrammHK2Code": "-1",
	} {
		rec := get(t, s.handleLoxoneGet, "/loxone/get?name="+strings.ReplaceAll(name, "ß", "%C3%9F"))
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("get %s = %d %q, want 200 %q", name, rec.Code, rec.Body.String(), want)
		}
	}
	if !strings.Contains(logBuf.String(), `ProgrammHK2: "PARTY"`) {
		t.Errorf("missing log for unknown value: %q", logBuf.String())
	}
	for _, name := range []string{"ProgrammHK1", "ProgrammHK1Code", "BetriebszeitCode", "Nix"} {
		if rec := get(t, s.handleLoxoneGet, "/loxone/get?name="+name); rec.Code != http.StatusNotFound {
			t.Errorf("get %s = %d, want 404", name, rec.Code)
		}
	}
}

func TestLoxoneStatusWithoutProgramChannels(t *testing.T) {
	s := loxoneServer(t, boiler.Value{Name: "Betriebszeit", Value: float64(1)})
	body := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	if strings.Contains(body, "Code=") || strings.Contains(body, "ProgrammHK") {
		t.Errorf("derived keys without source channels:\n%s", body)
	}
}

func TestLoxoneStatusHidesChannels(t *testing.T) {
	p := service.NewPoller(fakeSource{
		{Name: "Kesseltemperatur", Unit: "°C", Value: 70.0},
		{Name: "Puffer mitte", Unit: "°C", Value: 120.0},
		{Name: "Vorlauf Ist 0", Unit: "°C", Value: 67.0},
	}, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.Run(ctx) // one poll, then returns

	s := NewServer(p, nil, nil, nil, nil, nil, fakeSettings{hide: []string{"VorlaufIst0"}, unconnected: true})
	rec := httptest.NewRecorder()
	s.handleLoxoneStatus(rec, httptest.NewRequest("GET", "/loxone/status", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "Kesseltemperatur=70\n") {
		t.Errorf("real value missing:\n%s", body)
	}
	for _, k := range []string{"Puffermitte=", "VorlaufIst0="} {
		if strings.Contains(body, k) {
			t.Errorf("%s should be hidden:\n%s", k, body)
		}
	}
	if got := s.loxoneHidden(p.Snapshot().Values, nil); strings.Join(got, ",") != "Puffer mitte,Vorlauf Ist 0" {
		t.Errorf("loxoneHidden = %v", got)
	}
}

type errSource struct{}

func (errSource) Poll(context.Context) ([]boiler.Value, error) { return nil, errors.New("timeout") }

func TestLoxoneStatusOfflineWithoutSuccessfulPoll(t *testing.T) {
	p := service.NewPoller(errSource{}, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go p.Run(ctx)
	for p.Snapshot().Updated.IsZero() {
		time.Sleep(time.Millisecond)
	}
	s := NewServer(p, nil, nil, nil, nil, nil, fakeSettings{})
	body := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	if !strings.HasPrefix(body, "online=0\nage=-1\n") {
		t.Errorf("status after failed poll:\n%s", body)
	}
}

func TestLoxoneCounters(t *testing.T) {
	s := counterServer(t)
	body := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	count := map[string]int{}
	for _, l := range strings.Split(body, "\n") {
		count[strings.SplitN(l, "=", 2)[0]]++
		count[l]++
	}
	for _, want := range counterLines {
		key := strings.SplitN(want, "=", 2)[0]
		if count[want] != 1 || count[key] != 1 {
			t.Errorf("status has %q %d times (key %d times), want once:\n%s", want, count[want], count[key], body)
		}
	}
	for name, want := range map[string]string{
		"waermegesamt": "1234.7", "PELLETSGESAMT": "100", "StartsGesamt": "8", "laufzeitgesamt": "10.02",
	} {
		if rec := get(t, s.handleLoxoneGet, "/loxone/get?name="+name); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("get %s = %d %q, want 200 %q", name, rec.Code, rec.Body.String(), want)
		}
	}

	help := get(t, s.handleLoxoneHelp, "/loxone").Body.String()
	for _, want := range []string{"WaermeGesamt=1234.7 [kWh]", "PelletsGesamt=100 [kg]", "StartsGesamt=8 ", "LaufzeitGesamt=10.02 [h]"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}

	metrics := get(t, s.handleMetrics, "/metrics").Body.String()
	for _, want := range []string{
		"# TYPE guntamatic_heat_total_kwh counter\nguntamatic_heat_total_kwh 1234.7\n",
		"# TYPE guntamatic_pellets_total_kg counter\nguntamatic_pellets_total_kg 100\n",
		"# TYPE guntamatic_burner_starts_total counter\nguntamatic_burner_starts_total 8\n",
		"# TYPE guntamatic_runtime_total_hours counter\nguntamatic_runtime_total_hours 10.02\n",
		"# TYPE guntamatic_insight_pellets_today_kg gauge\n",
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("metrics lack %q:\n%s", want, metrics)
		}
	}
}

func TestLoxoneTemplateCounters(t *testing.T) {
	body := get(t, counterServer(t).handleLoxoneTemplate, "/loxone/template").Body.String()
	var tpl vhiTemplate
	if err := xml.Unmarshal([]byte(body), &tpl); err != nil {
		t.Fatal(err)
	}
	found := map[string]int{}
	for _, c := range tpl.Cmds {
		found[c.Check]++
		if !strings.HasSuffix(c.Check, "Gesamt=") {
			continue
		}
		if c.MinVal != 0 || c.MaxVal < 1e9 || c.Comment != "Zähler" {
			t.Errorf("%s: MinVal=%v MaxVal=%v Comment=%q, want 0, ≥ 1e9, Zähler", c.Check, c.MinVal, c.MaxVal, c.Comment)
		}
	}
	for _, key := range []string{"WaermeGesamt=", "PelletsGesamt=", "StartsGesamt=", "LaufzeitGesamt="} {
		if found[key] != 1 {
			t.Errorf("template has %d commands %q, want 1", found[key], key)
		}
	}
	if strings.Contains(body, "e+") {
		t.Errorf("template has exponent notation, Loxone wants plain numbers:\n%s", body)
	}
}

func TestLoxoneCountersWithoutHistory(t *testing.T) {
	s := loxoneServer(t, issueChannels()...)
	for _, body := range []string{
		get(t, s.handleLoxoneStatus, "/loxone/status").Body.String(),
		get(t, s.handleLoxoneHelp, "/loxone").Body.String(),
		get(t, s.handleLoxoneTemplate, "/loxone/template").Body.String(),
		get(t, s.handleMetrics, "/metrics").Body.String(),
	} {
		if strings.Contains(body, "Gesamt") || strings.Contains(body, "_total_") {
			t.Errorf("counter keys without history:\n%s", body)
		}
	}
	if rec := get(t, s.handleLoxoneGet, "/loxone/get?name=WaermeGesamt"); rec.Code != http.StatusNotFound {
		t.Errorf("get WaermeGesamt = %d, want 404", rec.Code)
	}
}

// udpServer polls src once into a Server with a SQLite history (so KPIs exist) and a
// UDP push wired like main.go; it returns the server and the Miniserver side socket.
func udpServer(t *testing.T, src service.Source) (*Server, net.PacketConn) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP:", err)
	}
	t.Cleanup(func() { pc.Close() })
	db, err := store.OpenDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h := store.NewHistory(db, time.Minute, 48*time.Hour, store.PelletModel{NominalKW: 20, Efficiency: 0.8, KWhPerKg: 5}, store.Totals{}, false)

	p := service.NewPoller(src, time.Hour)
	s := NewServer(p, nil, nil, h, nil, nil, fakeSettings{hide: []string{"Betriebszeit"}})
	u, err := loxone.NewUDP(pc.LocalAddr().String(), time.Hour, s.loxoneFilter(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	u.SetMeta(s.LoxoneMeta)
	p.AddSink(h)
	p.AddSink(u)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.Run(ctx) // one poll, then returns
	return s, pc
}

// udpKeys collects the keys of all datagrams of one push.
func udpKeys(t *testing.T, pc net.PacketConn) map[string]bool {
	t.Helper()
	keys := map[string]bool{}
	buf := make([]byte, 65535)
	for wait := 2 * time.Second; ; wait = 200 * time.Millisecond {
		pc.SetReadDeadline(time.Now().Add(wait))
		n, _, err := pc.ReadFrom(buf)
		if err != nil {
			break
		}
		for _, l := range strings.Split(strings.TrimSuffix(string(buf[:n]), "\n"), "\n") {
			keys[strings.SplitN(l, "=", 2)[0]] = true
		}
	}
	if len(keys) == 0 {
		t.Fatal("no UDP push")
	}
	return keys
}

func bodyKeys(body string) map[string]bool {
	keys := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		keys[strings.SplitN(l, "=", 2)[0]] = true
	}
	return keys
}

func sameKeys(t *testing.T, status, udp map[string]bool) {
	t.Helper()
	for k := range status {
		if !udp[k] {
			t.Errorf("UDP lacks %s", k)
		}
	}
	for k := range udp {
		if !status[k] {
			t.Errorf("UDP has extra %s", k)
		}
	}
}

// pumpeChannels has PWarmwasser0 before Warmwasser0 and an X collision Foo1/PFoo1.
func pumpeChannels() []boiler.Value {
	return []boiler.Value{
		{Name: "PWarmwasser 0", Value: float64(1)},
		{Name: "Warmwasser 0", Unit: "°C", Value: 48.5},
		{Name: "PFoo1", Value: float64(7)},
		{Name: "Foo1", Value: float64(3)},
	}
}

func TestLoxoneStatusRenamedKeys(t *testing.T) {
	s := loxoneServer(t, pumpeChannels()...)
	body := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	if !strings.Contains(body, "\nPumpeWW0=1\n") || !strings.Contains(body, "\nPFoo1X=7\n") {
		t.Errorf("status lacks PumpeWW0=1 / PFoo1X=7:\n%s", body)
	}
	if strings.Contains("\n"+body, "\nPWarmwasser0=") || strings.Contains("\n"+body, "\nPFoo1=") {
		t.Errorf("status has old keys without legacyKeys:\n%s", body)
	}

	s.settings = fakeSettings{legacy: true}
	body = get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	for _, want := range []string{"\nWarmwasser0=48.5\nPWarmwasser0=1\n", "\nFoo1=3\nPFoo1=7\n", "\nPumpeWW0=1\n", "\nPFoo1X=7\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("legacy status lacks %q:\n%s", want, body)
		}
	}
}

func TestLoxoneUDPMatchesStatus(t *testing.T) {
	s, pc := udpServer(t, fakeSource(issueChannels()))
	udp := udpKeys(t, pc)
	status := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	sameKeys(t, bodyKeys(status), udp)
	for _, k := range []string{"online", "age", "updated", "readonly", "BetriebCode", "PelletsHeute", "WaermeHeute", "StartsHeute", "TaktGestern", "WaermeGesamt"} {
		if !udp[k] {
			t.Errorf("push lacks %s", k)
		}
	}
	if udp["Betriebszeit"] {
		t.Error("hidden channel pushed")
	}
	if !strings.Contains(status, "readonly=1\n") {
		t.Errorf("status lacks readonly=1:\n%s", status)
	}
}

func TestLoxoneUDPFailMatchesStatus(t *testing.T) {
	s, pc := udpServer(t, errSource{})
	udp := udpKeys(t, pc)
	status := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	sameKeys(t, bodyKeys(status), udp)
	if !strings.HasPrefix(status, "online=0\n") {
		t.Errorf("status after failed poll:\n%s", status)
	}
	for _, k := range []string{"online", "age", "updated", "readonly", "PelletsHeute", "WaermeGesamt"} {
		if !udp[k] {
			t.Errorf("fail push lacks %s", k)
		}
	}
	if udp["Betrieb"] || udp["BetriebCode"] {
		t.Error("fail push has channels")
	}
}

func TestLoxoneGetMeta(t *testing.T) {
	s, _ := udpServer(t, fakeSource(issueChannels()))
	status := get(t, s.handleLoxoneStatus, "/loxone/status").Body.String()
	pellets := ""
	for _, l := range strings.Split(status, "\n") {
		if v, ok := strings.CutPrefix(l, "PelletsHeute="); ok {
			pellets = v
		}
	}
	for name, want := range map[string]string{
		"online":               "1",
		"READONLY":             "1",
		"PelletsHeute":         pellets,
		"BetriebCode":          "3",
		"au%C3%9Fentemperatur": "18.4",
		"aussentemperatur":     "18.4",
		"Betriebszeit":         "1234", // hidden from status/UDP, still readable here
	} {
		if rec := get(t, s.handleLoxoneGet, "/loxone/get?name="+name); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("get %s = %d %q, want 200 %q", name, rec.Code, rec.Body.String(), want)
		}
	}
	if rec := get(t, s.handleLoxoneGet, "/loxone/get?name=Nix"); rec.Code != http.StatusNotFound || rec.Body.String() != "ERR: unknown channel Nix\n" {
		t.Errorf("get Nix = %d %q, want 404 ERR: unknown channel Nix", rec.Code, rec.Body.String())
	}
}

func TestLoxoneGetRenamedKeys(t *testing.T) {
	s := loxoneServer(t, pumpeChannels()...)
	for name, want := range map[string]string{
		"PumpeWW0": "1", "pwarmwasser0": "1", "PWarmwasser 0": "1", "Warmwasser0": "48.5",
		"PFoo1": "7", "pfoo1x": "7", "Foo1": "3",
	} {
		rec := get(t, s.handleLoxoneGet, "/loxone/get?name="+strings.ReplaceAll(name, " ", "%20"))
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("get %s = %d %q, want 200 %q", name, rec.Code, rec.Body.String(), want)
		}
	}
}

func TestLoxoneTemplateRenamedKeys(t *testing.T) {
	s := counterServer(t, pumpeChannels()...)
	for _, legacy := range []bool{false, true} {
		s.settings = fakeSettings{legacy: legacy}
		var tpl vhiTemplate
		if err := xml.Unmarshal(get(t, s.handleLoxoneTemplate, "/loxone/template").Body.Bytes(), &tpl); err != nil {
			t.Fatal(err)
		}
		checks := map[string]bool{}
		for _, c := range tpl.Cmds {
			checks[c.Check] = true
		}
		if !checks["PumpeWW0="] || checks["PWarmwasser0="] || !checks["PFoo1X="] || checks["PFoo1="] {
			t.Errorf("legacy=%v: template checks %v, want PumpeWW0= and PFoo1X= only", legacy, checks)
		}
		if !checks["StartsGesamt="] {
			t.Fatalf("template lacks the KPI keys: %v", checks)
		}
		for a := range checks {
			for b := range checks {
				if a != b && strings.HasSuffix(b, a) {
					t.Errorf("template check %s ends with %s", b, a)
				}
			}
		}
	}
}

func TestLoxoneHelpRenamedKeys(t *testing.T) {
	s := loxoneServer(t, pumpeChannels()...)
	s.settings = fakeSettings{legacy: true}
	help := get(t, s.handleLoxoneHelp, "/loxone").Body.String()
	if !strings.Contains(help, "  PumpeWW0=1 ") || strings.Contains(help, "PWarmwasser0=") {
		t.Errorf("help should list PumpeWW0=, not PWarmwasser0=:\n%s", help)
	}
}

// fakeDevice answers the circuit metadata /api/values asks for.
type fakeDevice struct{ DeviceReader }

func (fakeDevice) CircuitNames(context.Context) (map[int]string, error) { return nil, nil }
func (fakeDevice) ActiveCircuits(context.Context) ([]int, error)        { return nil, nil }
func (fakeDevice) CircuitPrograms(context.Context) (map[int]int, error) { return nil, nil }
func (fakeDevice) BoilerControls(context.Context) (int, map[int]boiler.DHW, error) {
	return -1, nil, nil
}
func (fakeDevice) CircuitSetpoints(context.Context) (map[int]boiler.CircuitSetpoint, error) {
	return nil, nil
}

func TestValuesLoxoneKeys(t *testing.T) {
	s := loxoneServer(t, pumpeChannels()...)
	s.sched = fakeDevice{}
	var got struct {
		LoxoneKeys map[string]string `json:"loxoneKeys"`
	}
	if err := json.Unmarshal(get(t, s.handleValues, "/api/values").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.LoxoneKeys["PWarmwasser 0"] != "PumpeWW0" || got.LoxoneKeys["PFoo1"] != "PFoo1X" || got.LoxoneKeys["Warmwasser 0"] != "Warmwasser0" {
		t.Errorf("loxoneKeys = %v", got.LoxoneKeys)
	}
}

func suspectChannels() []boiler.Value {
	return []boiler.Value{
		{Name: "Kesseltemperatur", Unit: "°C", Value: 70.0},
		{Name: "Puffer mitte", Unit: "°C", Value: 120.0},
		{Name: "Vorlauf Ist 0", Unit: "°C", Value: 45.0},
		{Name: "Vorlauf Ist 3", Unit: "°C", Value: 67.0},
		{Name: "Vorlauf Ist 4", Unit: "°C", Value: 67.0},
	}
}

func TestLoxoneTemplateSkipsHidden(t *testing.T) {
	s := loxoneServer(t, suspectChannels()...)
	s.settings = fakeSettings{hide: []string{"VorlaufIst4"}, unconnected: true}
	var tpl vhiTemplate
	if err := xml.Unmarshal(get(t, s.handleLoxoneTemplate, "/loxone/template").Body.Bytes(), &tpl); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, c := range tpl.Cmds {
		found[c.Check] = true
	}
	for check, want := range map[string]bool{
		"Kesseltemperatur=": true, "VorlaufIst3=": true, "Puffermitte=": false, "VorlaufIst4=": false,
	} {
		if found[check] != want {
			t.Errorf("template has %s: %v, want %v", check, found[check], want)
		}
	}
}

func TestValuesLoxoneSuspects(t *testing.T) {
	for _, c := range []struct {
		settings                 fakeSettings
		placeholders, candidates string
	}{
		{fakeSettings{}, "Puffer mitte", "Vorlauf Ist 3,Vorlauf Ist 4"},
		{fakeSettings{unconnected: true, hide: []string{"VorlaufIst4"}}, "", ""},
	} {
		s := loxoneServer(t, suspectChannels()...)
		s.sched = fakeDevice{}
		s.settings = c.settings
		var got struct {
			Placeholders []string `json:"loxonePlaceholders"`
			Candidates   []string `json:"loxoneHideCandidates"`
		}
		if err := json.Unmarshal(get(t, s.handleValues, "/api/values").Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if strings.Join(got.Placeholders, ",") != c.placeholders || strings.Join(got.Candidates, ",") != c.candidates {
			t.Errorf("%+v: placeholders = %q, candidates = %q", c.settings, got.Placeholders, got.Candidates)
		}
	}
}
