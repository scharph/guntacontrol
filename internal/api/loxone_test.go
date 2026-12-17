package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
	"guntacontrol/internal/service"
)

type fakeSettings struct{ maxAge time.Duration }

func (fakeSettings) AllowWrite() bool              { return false }
func (fakeSettings) ReadOnly() bool                { return true }
func (fakeSettings) SetReadOnly(bool) error        { return nil }
func (fakeSettings) OverviewCircuits() []int       { return nil }
func (f fakeSettings) LoxoneMaxAge() time.Duration { return f.maxAge }

type okSource struct{}

func (okSource) Poll(context.Context) ([]boiler.Value, error) {
	return []boiler.Value{{Name: "Puffer oben", Value: 55.1}}, nil
}

func loxoneStatus(t *testing.T, maxAge time.Duration) string {
	t.Helper()
	p := service.NewPoller(okSource{}, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.Run(ctx) // one immediate poll, then returns
	s := NewServer(p, nil, nil, nil, nil, nil, fakeSettings{maxAge: maxAge})
	rec := httptest.NewRecorder()
	s.Routes().ServeHTTP(rec, httptest.NewRequest("GET", "/loxone/status", nil))
	return rec.Body.String()
}

func TestLoxoneStatusFresh(t *testing.T) {
	body := loxoneStatus(t, time.Minute)
	for _, want := range []string{"online=1\n", "age=0\n", "Pufferoben=55.1\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("status %q lacks %q", body, want)
		}
	}
}

func TestLoxoneStatusStale(t *testing.T) {
	body := loxoneStatus(t, time.Nanosecond)
	if !strings.Contains(body, "online=0\n") {
		t.Errorf("stale data must report online=0, got %q", body)
	}
}
