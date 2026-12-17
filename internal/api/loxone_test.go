package api

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"guntacontrol/internal/boiler"
	"guntacontrol/internal/service"
)

type fakeSource []boiler.Value

func (f fakeSource) Poll(context.Context) ([]boiler.Value, error) { return f, nil }

type fakeSettings struct{}

func (fakeSettings) AllowWrite() bool        { return false }
func (fakeSettings) ReadOnly() bool          { return true }
func (fakeSettings) SetReadOnly(bool) error  { return nil }
func (fakeSettings) OverviewCircuits() []int { return nil }

// loxoneServer returns a server whose poller holds the given channel values.
func loxoneServer(t *testing.T, vals ...boiler.Value) http.Handler {
	t.Helper()
	prev := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(prev) })
	p := service.NewPoller(fakeSource(vals), 1<<62)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.Run(ctx) // one poll, then returns
	return NewServer(p, nil, nil, nil, nil, nil, fakeSettings{}).Routes()
}

func get(h http.Handler, url string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	return rec.Code, rec.Body.String()
}

var issueChannels = []boiler.Value{
	{Name: "Betrieb", Value: "REGELUNG"},
	{Name: "Programm", Value: "NORMAL"},
	{Name: "ProgammHK4", Value: "HEIZEN"},
	{Name: "ProgammHK0", Value: 0.0},
	{Name: "Betriebszeit", Value: 1234.0},
	{Name: "Kesseltemperatur", Value: 72.5},
	{Name: "Betriebsart", Value: "FOO"},
}

func TestLoxoneStatusCodes(t *testing.T) {
	h := loxoneServer(t, issueChannels...)
	code, body := get(h, "/loxone/status")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	for _, l := range []string{
		"online=1", "readonly=1",
		"Betrieb=REGELUNG", "Programm=NORMAL", "ProgammHK4=HEIZEN", "ProgammHK0=0",
		"BetriebCode=3", "ProgrammCode=1", "ProgrammHK4=HEIZEN", "ProgrammHK4Code=2",
		"ProgrammHK0=0", "ProgrammHK0Code=0",
		"Betriebszeit=1234", "Kesseltemperatur=72.5", "Betriebsart=FOO",
	} {
		if strings.Count("\n"+body, "\n"+l+"\n") != 1 {
			t.Errorf("want exactly one %q line in\n%s", l, body)
		}
	}
	if !strings.HasPrefix(body, "online=1\nupdated=") {
		t.Errorf("metadata missing:\n%s", body)
	}
	if n := strings.Count(body, "\n"); n != 3+7+6 {
		t.Errorf("got %d lines, want 16 (no extra keys):\n%s", n, body)
	}
}

func TestLoxoneGetCodes(t *testing.T) {
	h := loxoneServer(t, append(issueChannels, boiler.Value{Name: "ProgrammHK2", Value: "SOMMER"})...)
	cases := map[string]string{
		"Betrieb":         "REGELUNG",
		"betriebcode":     "3",
		"ProgrammCode":    "1",
		"ProgammHK4":      "HEIZEN",
		"programmhk4":     "HEIZEN",
		"PROGRAMMHK4CODE": "2",
		"ProgrammHK0":     "0",
		"ProgrammHK0Code": "0",
		"ProgrammHK2Code": "-1",
		"Betriebszeit":    "1234",
	}
	for name, want := range cases {
		code, body := get(h, "/loxone/get?name="+name)
		if code != http.StatusOK || body != want {
			t.Errorf("get %s: %d %q, want 200 %q", name, code, body, want)
		}
	}
	for _, name := range []string{"ProgrammHK1", "ProgrammHK1Code", "BetriebszeitCode"} {
		if code, _ := get(h, "/loxone/get?name="+name); code != http.StatusNotFound {
			t.Errorf("get %s: %d, want 404", name, code)
		}
	}
}
