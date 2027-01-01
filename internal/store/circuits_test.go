package store

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
)

func pump(name string, on bool) []boiler.Value {
	return []boiler.Value{{Name: name, Value: on}}
}

func TestCircuitDaysAcrossMidnight(t *testing.T) {
	h := NewHistory(nil, time.Minute, 72*time.Hour, testPellets, Totals{}, false)
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.Local)
	now := day.Add(36 * time.Hour) // noon of the second day
	// HK1 runs 22:00–02:00, sampled off the full minute so one sample spans midnight.
	for ts := day.Add(-30 * time.Second); ts.Before(now); ts = ts.Add(time.Minute) {
		on := !ts.Before(day.Add(22*time.Hour)) && ts.Before(day.Add(26*time.Hour))
		h.Add(ts, pump("Heizkreis 1", on))
	}
	got := h.CircuitDays(now, 3)
	if len(got) != 1 || got[0].Circuit != 1 || len(got[0].Days) != 3 {
		t.Fatalf("got %+v, want 3 days of circuit 1 only", got)
	}
	d := got[0].Days
	if d[1].Date != "2026-01-10" || d[1].Hours == nil || *d[1].Hours != 2 || d[1].Coverage != 1 {
		t.Errorf("first day = %+v, want 2 h, full coverage", d[1])
	}
	if d[2].Hours == nil || *d[2].Hours != 2 || d[2].Coverage != 1 {
		t.Errorf("today = %+v, want 2 h, full coverage of the elapsed part", d[2])
	}

	runs := h.CircuitRuns(day, now)
	if len(runs) != 1 || runs[0].Hours != 4 || len(runs[0].Spans) != 3 {
		t.Fatalf("runs = %+v, want off/on/off with 4 h", runs)
	}
	if s := runs[0].Spans; s[0].From != day.UnixMilli() || s[0].On || !s[1].On || s[2].To != now.UnixMilli() {
		t.Errorf("spans = %+v", s)
	}
}

func TestCircuitNoDataIsNotOff(t *testing.T) {
	h := NewHistory(nil, time.Minute, 72*time.Hour, testPellets, Totals{}, false)
	t0 := time.Date(2026, 1, 10, 8, 0, 0, 0, time.Local)
	h.Add(t0, pump("Heizkreis 0", true))
	h.Add(t0.Add(time.Hour), pump("Heizkreis 0", true)) // server was off for an hour
	h.Add(t0.Add(time.Hour+time.Minute), power(50))     // channel missing

	runs := h.CircuitRuns(t0, t0.Add(2*time.Hour))
	if len(runs) != 1 || len(runs[0].Spans) != 2 {
		t.Fatalf("runs = %+v, want two spans with a gap", runs)
	}
	if got := runs[0].Spans[0]; got.To-got.From != h.stale().Milliseconds() {
		t.Errorf("first span = %+v, want stale() long", got)
	}
	if got := runs[0].Spans[1]; got.To-got.From != time.Minute.Milliseconds() {
		t.Errorf("second span = %+v, want to end with the missing channel", got)
	}
	days := h.CircuitDays(t0.Add(2*time.Hour), 2)
	if days[0].Days[0].Hours != nil {
		t.Errorf("day without data = %+v, want nil hours", days[0].Days[0])
	}
}

func TestCircuitStateSurvivesRestart(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := NewHistory(db, time.Minute, time.Hour, testPellets, Totals{}, false)
	t0 := time.Now().Add(-30 * time.Minute)
	for i := 0; i < 12; i++ {
		h.Add(t0.Add(time.Duration(i)*time.Minute), pump("Heizkreis 2", i < 6))
	}
	h = NewHistory(db, time.Minute, time.Hour, testPellets, Totals{}, false)
	runs := h.CircuitRuns(t0.Add(-time.Minute), time.Now())
	if len(runs) != 1 || runs[0].Circuit != 2 || math.Abs(runs[0].Hours-0.1) > 1e-9 {
		t.Errorf("runs after restart = %+v, want circuit 2 with 0.1 h", runs)
	}
}
