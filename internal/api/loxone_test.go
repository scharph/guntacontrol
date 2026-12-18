package api

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
	"guntacontrol/internal/service"
)

type fakeSource []boiler.Value

func (f fakeSource) Poll(context.Context) ([]boiler.Value, error) { return f, nil }

type fakeSettings struct {
	hide        []string
	unconnected bool
}

func (fakeSettings) AllowWrite() bool               { return false }
func (fakeSettings) ReadOnly() bool                 { return true }
func (fakeSettings) SetReadOnly(bool) error         { return nil }
func (fakeSettings) OverviewCircuits() []int        { return nil }
func (f fakeSettings) LoxoneHide() ([]string, bool) { return f.hide, f.unconnected }
func (fakeSettings) LoxoneMaxAge() time.Duration    { return time.Hour }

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
	if got := s.loxoneHidden(p.Snapshot().Values); strings.Join(got, ",") != "Puffer mitte,Vorlauf Ist 0" {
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
