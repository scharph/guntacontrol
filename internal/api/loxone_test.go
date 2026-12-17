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
