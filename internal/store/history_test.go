package store

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
)

func TestRateCycling(t *testing.T) {
	cases := []struct {
		starts int
		cycle  float64
		want   string
	}{
		{0, 0, ""},
		{3, 180, "good"},
		{5, 120, "good"},
		{8, 150, "fair"},  // starts in the middle band
		{4, 90, "fair"},   // cycle in the middle band
		{12, 150, "poor"}, // too many starts
		{2, 45, "poor"},   // runs too short
	}
	for _, c := range cases {
		if got := rateCycling(c.starts, c.cycle); got != c.want {
			t.Errorf("rateCycling(%d, %v) = %q, want %q", c.starts, c.cycle, got, c.want)
		}
	}
}

// testHistory builds a History over one synthetic day without a database: the burner
// runs at runPct for the first runFor of every period, outdoor is constant.
func testHistory(day time.Time, period, runFor time.Duration, runPct, outdoor float64) *History {
	idx := make(map[string]int, len(HistoryChannels))
	for i, c := range HistoryChannels {
		idx[c] = i
	}
	h := &History{
		interval:  time.Minute,
		retention: 48 * time.Hour,
		idx:       idx,
		pellets:   PelletModel{NominalKW: 20, Efficiency: 0.8, KWhPerKg: 5},
	}
	for ts := day; ts.Before(day.Add(24 * time.Hour)); ts = ts.Add(time.Minute) {
		row := make([]float64, len(HistoryChannels))
		for i := range row {
			row[i] = math.NaN()
		}
		row[idx["Aussentemperatur"]] = outdoor
		row[idx[runningChannel]] = 0
		if ts.Sub(day)%period < runFor {
			row[idx[runningChannel]] = runPct
		}
		h.samples = append(h.samples, sample{T: ts, V: row})
	}
	return h
}

func TestDayInsightPellets(t *testing.T) {
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.Local)
	// 4 runs of 3 h at 50 % → 12 h × 10 kW = 120 kWh heat → 150 kWh fuel → 30 kg.
	h := testHistory(day, 6*time.Hour, 3*time.Hour, 50, 2)
	d := h.dayInsight(day, day.Add(24*time.Hour))

	if d.Starts == nil || *d.Starts != 3 { // the first run starts with the day, not counted
		t.Fatalf("starts = %v, want 3", d.Starts)
	}
	if d.HeatKWh == nil || math.Abs(*d.HeatKWh-120) > 0.5 {
		t.Errorf("heat = %v, want ≈120 kWh", d.HeatKWh)
	}
	if d.PelletsKg == nil || math.Abs(*d.PelletsKg-30) > 0.2 {
		t.Errorf("pellets = %v, want ≈30 kg", d.PelletsKg)
	}
	if d.DegreeDays == nil || *d.DegreeDays != 18 {
		t.Errorf("degree days = %v, want 18", d.DegreeDays)
	}
	if d.Rating != "good" {
		t.Errorf("rating = %q, want good", d.Rating)
	}
}

func TestDegreeDaysAboveHeatingLimit(t *testing.T) {
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, time.Local)
	h := testHistory(day, 24*time.Hour, 30*time.Minute, 60, 18)
	d := h.dayInsight(day, day.Add(24*time.Hour))
	if d.DegreeDays == nil || *d.DegreeDays != 0 {
		t.Errorf("degree days = %v, want 0 above the heating limit", d.DegreeDays)
	}
}

func TestSummarize(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	days := []DayInsight{
		{Coverage: 1, PelletsKg: f(20), DegreeDays: f(15), Starts: i(4), RuntimeHours: f(10)},
		{Coverage: 1, PelletsKg: f(30), DegreeDays: f(25), Starts: i(6), RuntimeHours: f(14)},
		{Coverage: 0.4, PelletsKg: f(99), DegreeDays: f(99), Starts: i(99)}, // incomplete: ignored
	}
	s := summarize(days)
	if s.Days != 2 || s.PelletsKg != 50 || s.DegreeDays != 40 {
		t.Fatalf("summary = %+v", s)
	}
	if *s.KgPerDay != 25 || *s.KgPerDegree != 1.25 || *s.StartsPerDay != 5 || *s.AvgCycleMin != 144 {
		t.Errorf("kg/day=%v kg/HGT=%v starts/day=%v cycle=%v", *s.KgPerDay, *s.KgPerDegree, *s.StartsPerDay, *s.AvgCycleMin)
	}
}

var testPellets = PelletModel{NominalKW: 20, Efficiency: 0.8, KWhPerKg: 5}

// power is one poll carrying only the modulation channel.
func power(pct float64) []boiler.Value {
	return []boiler.Value{{Name: runningChannel, Value: pct}}
}

func TestTotalsMatchDayInsight(t *testing.T) {
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.Local)
	h := NewHistory(nil, time.Minute, 48*time.Hour, testPellets, Totals{})
	// Runs of 3 h at 50 % every 6 h, starting with the day.
	for ts := day; ts.Before(day.Add(24 * time.Hour)); ts = ts.Add(time.Minute) {
		pct := 0.0
		if ts.Sub(day)%(6*time.Hour) < 3*time.Hour {
			pct = 50
		}
		h.Add(ts, power(pct))
	}
	h.Add(day.Add(24*time.Hour), power(0)) // books the last sample of the day
	got := h.Totals()
	d := h.dayInsight(day, day.Add(24*time.Hour))

	if got.Starts != *d.Starts {
		t.Errorf("starts = %d, dayInsight %d", got.Starts, *d.Starts)
	}
	for _, c := range []struct {
		name      string
		got, want float64
	}{
		{"heat", got.HeatKWh, *d.HeatKWh},
		{"pellets", got.PelletsKg, *d.PelletsKg},
		{"runtime", got.RuntimeHours, *d.RuntimeHours},
	} {
		if math.Abs(c.got-c.want) > 0.1 {
			t.Errorf("%s = %v, dayInsight %v", c.name, c.got, c.want)
		}
	}
	if math.Abs(got.HeatKWh-120) > 0.01 || math.Abs(got.RuntimeHours-12) > 1e-9 {
		t.Errorf("totals = %+v, want 120 kWh in 12 h", got)
	}
}

func TestTotalsGapCappedAtStale(t *testing.T) {
	h := NewHistory(nil, time.Minute, 48*time.Hour, testPellets, Totals{})
	t0 := time.Date(2026, 1, 10, 8, 0, 0, 0, time.Local)
	h.Add(t0, power(50))
	h.Add(t0.Add(time.Hour), power(50)) // server was off for an hour
	got := h.Totals()
	if want := h.stale().Hours(); math.Abs(got.RuntimeHours-want) > 1e-9 {
		t.Errorf("runtime = %v h, want stale() = %v h", got.RuntimeHours, want)
	}
	if want := 0.5 * 20 * h.stale().Hours(); math.Abs(got.HeatKWh-want) > 1e-9 {
		t.Errorf("heat = %v kWh, want %v", got.HeatKWh, want)
	}
}

func TestTotalsNeverDecrease(t *testing.T) {
	h := NewHistory(nil, time.Minute, 48*time.Hour, testPellets, Totals{})
	t0 := time.Date(2026, 1, 10, 8, 0, 0, 0, time.Local)
	steps := []struct {
		at  time.Duration
		pct float64
	}{
		{0, 0}, {time.Minute, 60}, {2 * time.Minute, math.NaN()}, {3 * time.Minute, 40},
		{90 * time.Second, 80}, // clock went backwards
		{4 * time.Minute, 0}, {2 * time.Hour, 70}, {3 * time.Hour, 70}, {3*time.Hour + time.Minute, -5},
	}
	var last Totals
	for i, s := range steps {
		h.Add(t0.Add(s.at), power(s.pct))
		got := h.Totals()
		if got.HeatKWh < last.HeatKWh || got.PelletsKg < last.PelletsKg ||
			got.Starts < last.Starts || got.RuntimeHours < last.RuntimeHours {
			t.Fatalf("step %d: totals decreased from %+v to %+v", i, last, got)
		}
		last = got
	}
	if last.Starts != 3 || last.HeatKWh <= 0 {
		t.Errorf("totals = %+v, want 3 starts and some heat", last)
	}
}

func TestTotalsKeepPelletsOnModelChange(t *testing.T) {
	h := NewHistory(nil, time.Minute, 48*time.Hour, testPellets, Totals{})
	t0 := time.Date(2026, 1, 10, 8, 0, 0, 0, time.Local)
	h.Add(t0, power(50))
	h.Add(t0.Add(time.Minute), power(50)) // 1 min at 10 kW, 0.8, 5 kWh/kg
	before := h.Totals().PelletsKg
	h.pellets = PelletModel{NominalKW: 20, Efficiency: 0.5, KWhPerKg: 4}
	if got := h.Totals().PelletsKg; got != before {
		t.Fatalf("pellets changed with the model: %v -> %v", before, got)
	}
	h.Add(t0.Add(2*time.Minute), power(0))
	want := 10.0/60/0.8/5 + 10.0/60/0.5/4
	if got := h.Totals().PelletsKg; math.Abs(got-want) > 1e-9 {
		t.Errorf("pellets = %v, want %v (each minute with its own model)", got, want)
	}
}

func TestTotalsSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	offset := Totals{HeatKWh: 1000, PelletsKg: 200, Starts: 50, RuntimeHours: 300}
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHistory(db, time.Minute, 48*time.Hour, testPellets, offset)
	t0 := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	for i, pct := range []float64{0, 50, 50, 0, 80, 80} {
		h.Add(t0.Add(time.Duration(i)*time.Minute), power(pct))
	}
	before := h.Totals()
	if before.Starts != offset.Starts+2 || math.Abs(before.RuntimeHours-offset.RuntimeHours-3.0/60) > 1e-9 {
		t.Fatalf("totals before restart = %+v", before)
	}
	db.Close()

	db, err = OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h = NewHistory(db, time.Minute, 48*time.Hour, testPellets, offset)
	if got := h.Totals(); got != before {
		t.Fatalf("totals after restart = %+v, want %+v", got, before)
	}

	stored := map[string]float64{}
	rows, err := db.Query(`SELECT name, value FROM counters`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		var v float64
		if err := rows.Scan(&name, &v); err != nil {
			t.Fatal(err)
		}
		stored[name] = v
	}
	rows.Close()
	want := map[string]float64{
		"heat_kwh":   before.HeatKWh - offset.HeatKWh,
		"pellets_kg": before.PelletsKg - offset.PelletsKg,
		"starts":     2,
		"runtime_s":  180,
	}
	for name, v := range want {
		if got, ok := stored[name]; !ok || math.Abs(got-v) > 1e-9 {
			t.Errorf("counters[%s] = %v (present %v), want %v without offset", name, got, ok, v)
		}
	}

	// The first sample after the restart books the last one before it, capped at stale().
	h.Add(t0.Add(time.Hour), power(0))
	if got := h.Totals().RuntimeHours - before.RuntimeHours; math.Abs(got-h.stale().Hours()) > 1e-9 {
		t.Errorf("runtime booked across restart = %v h, want stale() = %v h", got, h.stale().Hours())
	}
}

func TestPruneKeepsCounters(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := NewHistory(db, time.Minute, time.Hour, testPellets, Totals{})
	t0 := time.Now().Add(-3 * time.Hour)
	h.Add(t0, power(0))
	h.Add(t0.Add(time.Minute), power(50))
	h.Add(t0.Add(2*time.Minute), power(0))
	before := h.Totals()
	h.prune()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("samples after prune = %d (%v), want 0", n, err)
	}
	if got := NewHistory(db, time.Minute, time.Hour, testPellets, Totals{}).Totals(); got != before || got.Starts != 1 {
		t.Errorf("totals after prune = %+v, want %+v", got, before)
	}
}
