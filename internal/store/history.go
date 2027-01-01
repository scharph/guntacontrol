package store

import (
	"database/sql"
	"log"
	"math"
	"strconv"
	"sync"
	"time"

	"guntacontrol/internal/boiler"
)

// HistoryChannels are the numeric daqdata channels recorded for the Auswertung.
// Order is fixed: each in-memory sample stores values in this order.
var HistoryChannels = []string{
	"Aussentemperatur",
	"Kesseltemperatur",
	"Puffer oben",
	"Puffer unten",
	"Warmwasser 0",
	"Leistung",
	"Pufferladung",
	// Flow temperatures per heating circuit — recorded for the heating-curve view
	// (outdoor temperature vs. actual flow).
	"Vorlauf Ist 0",
	"Vorlauf Ist 1",
	"Vorlauf Ist 2",
	"Vorlauf Ist 3",
	"Vorlauf Ist 4",
	"Vorlauf Ist 5",
	"Vorlauf Ist 6",
	"Vorlauf Ist 7",
	"Vorlauf Ist 8",
	// Circuit pump state (EIN/AUS as 1/0) — recorded for the circuit runtimes.
	"Heizkreis 0",
	"Heizkreis 1",
	"Heizkreis 2",
	"Heizkreis 3",
	"Heizkreis 4",
	"Heizkreis 5",
	"Heizkreis 6",
	"Heizkreis 7",
	"Heizkreis 8",
}

// runningChannel drives the burner-running gate (starts, runtime, cycle length):
// the boiler is considered to be firing while its modulation is above zero.
const runningChannel = "Leistung"

// sample is one recorded poll in HistoryChannels order (NaN marks absent values).
type sample struct {
	T time.Time
	V []float64
}

// History is a continuous time series backed by SQLite (table "samples"). For fast
// chart/insight computation it also keeps the retention window in an in-memory ring,
// loaded from the database on start and kept in sync on every Add.
type History struct {
	mu        sync.RWMutex
	interval  time.Duration
	retention time.Duration
	db        *sql.DB
	idx       map[string]int // channel -> position in sample.V
	samples   []sample
	pellets   PelletModel
	counted   counters  // running counters as stored in table "counters"
	offset    Totals    // start values from the configuration, added on output only
	backfill  bool      // count the stored samples once when "counters" is empty
	since     time.Time // start of the running counters (row "since"), zero = unknown
}

// Totals are the running counters (stored value + configured offset).
type Totals struct {
	HeatKWh      float64
	PelletsKg    float64
	Starts       int
	RuntimeHours float64
}

// counters is the persisted, unrounded counter state (one row each in "counters").
type counters struct {
	heatKWh, pelletsKg, starts, runtimeS float64
}

// PelletModel converts the recorded modulation into heat and pellets: heat output =
// Leistung % × NominalKW, fuel = heat / Efficiency, pellets = fuel / KWhPerKg.
type PelletModel struct {
	NominalKW  float64
	Efficiency float64
	KWhPerKg   float64
}

// NewHistory loads the retention window and the running counters from db (nil = in
// memory only); offset is added to the counters by Totals. With backfill, empty counters
// are computed once from all samples still in the database.
func NewHistory(db *sql.DB, interval, retention time.Duration, pellets PelletModel, offset Totals, backfill bool) *History {
	idx := make(map[string]int, len(HistoryChannels))
	for i, c := range HistoryChannels {
		idx[c] = i
	}
	h := &History{
		interval:  interval,
		retention: retention,
		db:        db,
		idx:       idx,
		pellets:   pellets,
		offset:    offset,
		backfill:  backfill,
	}
	h.load()
	return h
}

// Add records one poll's values. Only HistoryChannels are kept, as float64 (bool
// EIN/AUS becomes 1/0). Rows go to SQLite and the in-memory ring.
func (h *History) Add(ts time.Time, vals []boiler.Value) {
	row := make([]float64, len(HistoryChannels))
	for i := range row {
		row[i] = math.NaN()
	}
	for _, v := range vals {
		pos, ok := h.idx[v.Name]
		if !ok {
			continue
		}
		switch x := v.Value.(type) {
		case float64:
			row[pos] = x
		case bool:
			if x {
				row[pos] = 1
			} else {
				row[pos] = 0
			}
		}
	}
	h.mu.Lock()
	var c counters
	if len(h.samples) > 0 {
		c = h.count(h.samples[len(h.samples)-1], ts, row)
	}
	h.counted.add(c)
	h.samples = append(h.samples, sample{T: ts, V: row})
	cutoff := ts.Add(-h.retention)
	if len(h.samples) > 0 && h.samples[0].T.Before(cutoff) {
		keep := 0
		for keep < len(h.samples) && h.samples[keep].T.Before(cutoff) {
			keep++
		}
		h.samples = append(h.samples[:0], h.samples[keep:]...)
	}
	h.mu.Unlock()
	h.persist(ts, row, c)
}

// count returns what the previous sample adds to the running counters for the time
// until ts, capped at stale() like dayInsight; a start counts when the burner was off
// before and runs now. Live counting and the backfill share it.
func (h *History) count(prev sample, ts time.Time, row []float64) (c counters) {
	pos := h.idx[runningChannel]
	running := func(v []float64) bool { return !math.IsNaN(v[pos]) && v[pos] > 0 }
	if !running(prev.V) {
		if running(row) {
			c.starts = 1
		}
		return c
	}
	d := min(ts.Sub(prev.T), h.stale())
	if d < 0 {
		d = 0
	}
	c.runtimeS = d.Seconds()
	if pm := h.pellets; pm.NominalKW > 0 && pm.Efficiency > 0 && pm.KWhPerKg > 0 {
		c.heatKWh = prev.V[pos] / 100 * pm.NominalKW * d.Hours()
		c.pelletsKg = c.heatKWh / pm.Efficiency / pm.KWhPerKg
	}
	return c
}

func (c *counters) add(d counters) {
	c.heatKWh += d.heatKWh
	c.pelletsKg += d.pelletsKg
	c.starts += d.starts
	c.runtimeS += d.runtimeS
}

// CountersSince is when the running counters started (the oldest backfilled sample or
// the first start with an empty counters table); zero = unknown (older installation).
func (h *History) CountersSince() time.Time {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.since
}

// Totals returns the running counters plus the configured offset, unrounded.
func (h *History) Totals() Totals {
	h.mu.RLock()
	defer h.mu.RUnlock()
	c, o := h.counted, h.offset
	return Totals{
		HeatKWh:      c.heatKWh + o.HeatKWh,
		PelletsKg:    c.pelletsKg + o.PelletsKg,
		Starts:       int(c.starts) + o.Starts,
		RuntimeHours: c.runtimeS/3600 + o.RuntimeHours,
	}
}

// persist writes the non-NaN channels of one sample to SQLite and adds the counter
// increments c, in a single transaction. Adding (not overwriting) keeps the stored
// totals intact even if loading them failed at start.
func (h *History) persist(ts time.Time, row []float64, c counters) {
	if h.db == nil {
		return
	}
	tx, err := h.db.Begin()
	if err != nil {
		log.Printf("history: begin failed: %v", err)
		return
	}
	stmt, err := tx.Prepare(`INSERT INTO samples(ts, channel, value) VALUES(?, ?, ?)`)
	if err != nil {
		tx.Rollback()
		log.Printf("history: prepare failed: %v", err)
		return
	}
	ms := ts.UnixMilli()
	for i, v := range row {
		if math.IsNaN(v) {
			continue
		}
		if _, err := stmt.Exec(ms, HistoryChannels[i], v); err != nil {
			stmt.Close()
			tx.Rollback()
			log.Printf("history: insert failed: %v", err)
			return
		}
	}
	stmt.Close()
	for _, kv := range []struct {
		name string
		v    float64
	}{{"heat_kwh", c.heatKWh}, {"pellets_kg", c.pelletsKg}, {"starts", c.starts}, {"runtime_s", c.runtimeS}} {
		if _, err := tx.Exec(`INSERT INTO counters(name, value, updated) VALUES(?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET value = value + excluded.value, updated = excluded.updated`,
			kv.name, kv.v, ms); err != nil {
			tx.Rollback()
			log.Printf("history: counter update failed: %v", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("history: commit failed: %v", err)
	}
}

// ---- chart series ----

// Point is one charted sample (x = unix millis, y = value).
type Point struct {
	X int64   `json:"x"`
	Y float64 `json:"y"`
}

// Series is one channel's downsampled points over a time range.
type Series struct {
	Channel string  `json:"channel"`
	Unit    string  `json:"unit"`
	Points  []Point `json:"points"`
}

// Range returns up to maxPoints per channel over [from, to], bucket-averaged.
func (h *History) Range(from, to time.Time, channels []string, maxPoints int, units map[string]string) []Series {
	if maxPoints <= 0 {
		maxPoints = 500
	}
	h.mu.RLock()
	defer h.mu.RUnlock()

	span := to.Sub(from)
	if span <= 0 {
		return nil
	}
	bucket := span / time.Duration(maxPoints)
	if bucket <= 0 {
		bucket = time.Millisecond
	}

	type acc struct {
		sum float64
		n   int
	}
	out := make([]Series, 0, len(channels))
	for _, ch := range channels {
		pos, ok := h.idx[ch]
		if !ok {
			continue
		}
		buckets := make(map[int64]*acc)
		for _, s := range h.samples {
			if s.T.Before(from) || s.T.After(to) {
				continue
			}
			y := s.V[pos]
			if math.IsNaN(y) {
				continue
			}
			key := int64(s.T.Sub(from) / bucket)
			a := buckets[key]
			if a == nil {
				a = &acc{}
				buckets[key] = a
			}
			a.sum += y
			a.n++
		}
		pts := make([]Point, 0, len(buckets))
		for key, a := range buckets {
			t := from.Add(time.Duration(key)*bucket + bucket/2)
			pts = append(pts, Point{X: t.UnixMilli(), Y: round1(a.sum / float64(a.n))})
		}
		sortPoints(pts)
		out = append(out, Series{Channel: ch, Unit: units[ch], Points: pts})
	}
	return out
}

func sortPoints(p []Point) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && p[j-1].X > p[j].X; j-- {
			p[j-1], p[j] = p[j], p[j-1]
		}
	}
}

// ---- daily insights ----

// DayInsight summarizes one calendar day; nil fields had no data.
type DayInsight struct {
	Date         string   `json:"date"`
	Coverage     float64  `json:"coverage"`
	Starts       *int     `json:"starts,omitempty"`
	RuntimeHours *float64 `json:"runtimeHours,omitempty"`
	AvgCycleMin  *float64 `json:"avgCycleMinutes,omitempty"`
	Outdoor      *float64 `json:"outdoor,omitempty"`
	KesselRun    *float64 `json:"kesselRunning,omitempty"`
	PowerRun     *float64 `json:"powerRunning,omitempty"`
	BufferTop    *float64 `json:"bufferTop,omitempty"`
	// HeatKWh is the estimated heat output, PelletsKg the estimated pellet use.
	HeatKWh   *float64 `json:"heatKWh,omitempty"`
	PelletsKg *float64 `json:"pelletsKg,omitempty"`
	// DegreeDays is the day's Heizgradtag value (20/12: 20 − Tm when Tm < 12 °C).
	DegreeDays *float64 `json:"degreeDays,omitempty"`
	// Rating grades the burner cycling: good | fair | poor (see rateCycling).
	Rating string `json:"rating,omitempty"`
}

// Summary aggregates the complete days (coverage ≥ completeCoverage) of the range.
type Summary struct {
	Days         int      `json:"days"`
	PelletsKg    float64  `json:"pelletsKg"`
	KgPerDay     *float64 `json:"kgPerDay,omitempty"`
	DegreeDays   float64  `json:"degreeDays"`
	KgPerDegree  *float64 `json:"kgPerDegreeDay,omitempty"`
	StartsPerDay *float64 `json:"startsPerDay,omitempty"`
	AvgCycleMin  *float64 `json:"avgCycleMinutes,omitempty"`
}

// completeCoverage is the data coverage from which a day counts into the Summary.
const completeCoverage = 0.9

// Degree-day base (Heizgradtage 20/12, as used in Austria): days with a mean outdoor
// temperature below heatingLimit count indoorBase − Tm.
const (
	indoorBase   = 20.0
	heatingLimit = 12.0
)

// rateCycling grades a day's burner cycling following common pellet-boiler guidance:
// few long runs are good (≤ 5 starts, ≥ 2 h per run), many short ones poor (> 10 starts
// or < 1 h per run). The worse of both criteria wins; days without runs are unrated.
func rateCycling(starts int, avgCycleMin float64) string {
	if starts == 0 {
		return ""
	}
	grade := func(good, poor bool) int {
		switch {
		case poor:
			return 2
		case good:
			return 0
		}
		return 1
	}
	g := max(grade(starts <= 5, starts > 10), grade(avgCycleMin >= 120, avgCycleMin < 60))
	return []string{"good", "fair", "poor"}[g]
}

// Hint is a rule-based observation about recent operation.
type Hint struct {
	Level  string `json:"level"` // info | warn
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// Insights is the Auswertung payload: per-day rows plus hints.
type Insights struct {
	Days    []DayInsight `json:"days"`
	Summary Summary      `json:"summary"`
	Hints   []Hint       `json:"hints"`
	// CountersSince is the start of the running counters (unix millis), if known.
	CountersSince *int64 `json:"countersSince,omitempty"`
}

// Insights computes the last `days` calendar days (today included) and a few hints.
func (h *History) Insights(days int) Insights {
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	out := Insights{Days: []DayInsight{}, Hints: []Hint{}}
	for i := days - 1; i >= 0; i-- {
		from := today.AddDate(0, 0, -i)
		to := from.AddDate(0, 0, 1)
		if to.After(now) {
			to = now
		}
		out.Days = append(out.Days, h.dayInsight(from, to))
	}
	out.Summary = summarize(out.Days)
	out.Hints = h.hints(out.Days)
	if s := h.CountersSince(); !s.IsZero() {
		ms := s.UnixMilli()
		out.CountersSince = &ms
	}
	return out
}

// summarize aggregates the complete days of a range.
func summarize(days []DayInsight) Summary {
	var s Summary
	var starts int
	var runtimeH float64
	for _, d := range days {
		if d.Coverage < completeCoverage || d.PelletsKg == nil {
			continue
		}
		s.Days++
		s.PelletsKg += *d.PelletsKg
		if d.DegreeDays != nil {
			s.DegreeDays += *d.DegreeDays
		}
		if d.Starts != nil {
			starts += *d.Starts
		}
		if d.RuntimeHours != nil {
			runtimeH += *d.RuntimeHours
		}
	}
	if s.Days == 0 {
		return s
	}
	n := float64(s.Days)
	s.KgPerDay = ptrf(round1(s.PelletsKg / n))
	if s.DegreeDays > 0 {
		s.KgPerDegree = ptrf(math.Round(s.PelletsKg/s.DegreeDays*100) / 100)
	}
	s.StartsPerDay = ptrf(round1(float64(starts) / n))
	if starts > 0 {
		s.AvgCycleMin = ptrf(round1(runtimeH * 60 / float64(starts)))
	}
	s.PelletsKg = round1(s.PelletsKg)
	s.DegreeDays = round1(s.DegreeDays)
	return s
}

// stale caps how long one sample's value is trusted when the next is missing.
func (h *History) stale() time.Duration {
	s := 3*h.interval + time.Minute
	if s < 2*time.Minute {
		s = 2 * time.Minute
	}
	return s
}

func (h *History) dayInsight(from, to time.Time) DayInsight {
	d := DayInsight{Date: from.Format("2006-01-02")}
	h.mu.RLock()
	defer h.mu.RUnlock()

	posRun := h.idx[runningChannel]
	posOut := h.idx["Aussentemperatur"]
	posKes := h.idx["Kesseltemperatur"]
	posBuf := h.idx["Puffer oben"]
	stale := h.stale()

	var covered, runDur time.Duration
	var starts int
	var outSum, outDur float64
	var kesSum, powSum, powDur float64
	var bufSum, bufDur float64
	prevRunning := false
	havePrev := false

	within := make([]sample, 0, 512)
	for _, s := range h.samples {
		if s.T.Before(from) || !s.T.Before(to) {
			continue
		}
		within = append(within, s)
	}
	for i, s := range within {
		segEnd := to
		if i+1 < len(within) {
			if within[i+1].T.Before(segEnd) {
				segEnd = within[i+1].T
			}
		}
		if lim := s.T.Add(stale); segEnd.After(lim) {
			segEnd = lim
		}
		dur := segEnd.Sub(s.T)
		if dur < 0 {
			dur = 0
		}
		covered += dur

		running := !math.IsNaN(s.V[posRun]) && s.V[posRun] > 0
		if havePrev && running && !prevRunning {
			starts++
		}
		if running {
			runDur += dur
			if !math.IsNaN(s.V[posKes]) {
				kesSum += s.V[posKes] * dur.Seconds()
			}
			if !math.IsNaN(s.V[posRun]) {
				powSum += s.V[posRun] * dur.Seconds()
			}
			powDur += dur.Seconds()
		}
		if !math.IsNaN(s.V[posOut]) {
			outSum += s.V[posOut] * dur.Seconds()
			outDur += dur.Seconds()
		}
		if !math.IsNaN(s.V[posBuf]) {
			bufSum += s.V[posBuf] * dur.Seconds()
			bufDur += dur.Seconds()
		}
		prevRunning, havePrev = running, true
	}

	dayLen := to.Sub(from)
	if dayLen > 0 {
		d.Coverage = clamp01(covered.Seconds() / dayLen.Seconds())
	}
	if len(within) == 0 {
		return d
	}
	st := starts
	d.Starts = &st
	rh := round1(runDur.Hours())
	d.RuntimeHours = &rh
	if starts > 0 {
		c := round1(runDur.Minutes() / float64(starts))
		d.AvgCycleMin = &c
	}
	if d.AvgCycleMin != nil {
		d.Rating = rateCycling(starts, *d.AvgCycleMin)
	}
	if outDur > 0 {
		tm := outSum / outDur
		d.Outdoor = ptrf(round1(tm))
		hdd := 0.0
		if tm < heatingLimit {
			hdd = indoorBase - tm
		}
		d.DegreeDays = ptrf(round1(hdd))
	}
	if powDur > 0 {
		d.KesselRun = ptrf(round1(kesSum / powDur))
		d.PowerRun = ptrf(round1(powSum / powDur))
	}
	// powSum is ∫ Leistung % dt over the running time, in %·s.
	if pm := h.pellets; pm.NominalKW > 0 && pm.Efficiency > 0 && pm.KWhPerKg > 0 {
		heat := powSum / 100 * pm.NominalKW / 3600
		d.HeatKWh = ptrf(round1(heat))
		d.PelletsKg = ptrf(round1(heat / pm.Efficiency / pm.KWhPerKg))
	}
	if bufDur > 0 {
		d.BufferTop = ptrf(round1(bufSum / bufDur))
	}
	return d
}

func (h *History) hints(days []DayInsight) []Hint {
	hints := []Hint{}
	var recent []DayInsight
	for i := len(days) - 1; i >= 0 && len(recent) < 7; i-- {
		if days[i].Coverage > 0 {
			recent = append(recent, days[i])
		}
	}
	if len(recent) == 0 {
		hints = append(hints, Hint{
			Level:  "info",
			Title:  "Datensammlung läuft",
			Detail: "Noch keine Verlaufsdaten – die Auswertung füllt sich, während der Server läuft.",
		})
		return hints
	}

	for _, d := range recent {
		if d.Coverage >= 0.5 && d.Rating == "poor" {
			hints = append(hints, Hint{
				Level:  "warn",
				Title:  "Viele kurze Brennerläufe",
				Detail: "Am " + d.Date + ": " + itoa(*d.Starts) + " Starts bei Ø " + ftoa(*d.AvgCycleMin) + " min Laufzeit. Ziel sind ≤ 5 Starts/Tag und ≥ 2 h pro Lauf – jede Zündung kostet Strom, erzeugt die meisten Emissionen und nutzt das Zündelement ab. Puffer voll durchladen statt nachheizen.",
			})
			break
		}
	}

	if recent[0].Coverage < 0.5 {
		hints = append(hints, Hint{
			Level:  "info",
			Title:  "Lückenhafte Daten",
			Detail: "Für " + recent[0].Date + " liegen nur " + ftoa(recent[0].Coverage*100) + " % Abdeckung vor (Server war zeitweise aus).",
		})
	}

	if len(hints) == 0 {
		hints = append(hints, Hint{
			Level:  "info",
			Title:  "Unauffälliger Betrieb",
			Detail: "In den letzten Tagen keine Auffälligkeiten (Takten, Datenlücken) erkannt.",
		})
	}
	return hints
}

// ---- persistence (SQLite) ----

// load reads the running counters (missing rows = 0) and the retention window from
// SQLite into memory. An empty counters table is started (and backfilled) first.
func (h *History) load() {
	if h.db == nil {
		return
	}
	n, err := h.loadCounters()
	if err != nil {
		log.Printf("history: loading counters failed: %v", err)
	} else if n == 0 {
		h.startCounters()
	}
	samples, err := h.querySamples(time.Now().Add(-h.retention).UnixMilli())
	if err != nil {
		log.Printf("history: load failed: %v", err)
		return
	}
	h.samples = samples
	log.Printf("history: loaded %d samples from sqlite", len(h.samples))
}

// startCounters fills the empty counters table: with backfill from all stored samples
// (same steps as live counting), otherwise counting starts now. Either way the row
// "since" records the start for the UI.
func (h *History) startCounters() {
	since := time.UnixMilli(time.Now().UnixMilli()) // as stored, so a restart loads the same
	var c counters
	n := 0 // backfilled samples
	if h.backfill {
		all, err := h.querySamples(0)
		if err != nil {
			log.Printf("history: backfill failed: %v", err)
			return
		}
		for i := 1; i < len(all); i++ {
			c.add(h.count(all[i-1], all[i].T, all[i].V))
		}
		if len(all) > 0 {
			since = all[0].T
		}
		n = len(all)
	}
	tx, err := h.db.Begin()
	if err != nil {
		log.Printf("history: begin failed: %v", err)
		return
	}
	ms := time.Now().UnixMilli()
	for _, kv := range []struct {
		name string
		v    float64
	}{{"heat_kwh", c.heatKWh}, {"pellets_kg", c.pelletsKg}, {"starts", c.starts}, {"runtime_s", c.runtimeS},
		{"since", float64(since.UnixMilli())}} {
		if _, err := tx.Exec(`INSERT INTO counters(name, value, updated) VALUES(?, ?, ?)`, kv.name, kv.v, ms); err != nil {
			tx.Rollback()
			log.Printf("history: counter start failed: %v", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("history: commit failed: %v", err)
		return
	}
	h.counted, h.since = c, since
	if h.backfill {
		log.Printf("history: backfilled counters from %d samples since %s: %.1f kWh, %.1f kg, %.0f starts, %.2f h",
			n, since.Format(time.RFC3339), c.heatKWh, c.pelletsKg, c.starts, c.runtimeS/3600)
	}
}

// querySamples reads all samples from fromMs on, one per timestamp, ordered by time.
func (h *History) querySamples(fromMs int64) ([]sample, error) {
	rows, err := h.db.Query(
		`SELECT ts, channel, value FROM samples WHERE ts >= ? ORDER BY ts`, fromMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var samples []sample
	var cur *sample
	var curMs int64 = -1
	for rows.Next() {
		var ms int64
		var ch string
		var val float64
		if err := rows.Scan(&ms, &ch, &val); err != nil {
			return nil, err
		}
		if ms != curMs {
			row := make([]float64, len(HistoryChannels))
			for i := range row {
				row[i] = math.NaN()
			}
			samples = append(samples, sample{T: time.UnixMilli(ms), V: row})
			cur = &samples[len(samples)-1]
			curMs = ms
		}
		if pos, ok := h.idx[ch]; ok {
			cur.V[pos] = val
		}
	}
	return samples, rows.Err()
}

// loadCounters reads the counter rows and returns how many there were.
func (h *History) loadCounters() (n int, err error) {
	rows, err := h.db.Query(`SELECT name, value FROM counters`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var v float64
		if err := rows.Scan(&name, &v); err != nil {
			return n, err
		}
		n++
		switch name {
		case "heat_kwh":
			h.counted.heatKWh = v
		case "pellets_kg":
			h.counted.pelletsKg = v
		case "starts":
			h.counted.starts = v
		case "runtime_s":
			h.counted.runtimeS = v
		case "since":
			h.since = time.UnixMilli(int64(v))
		}
	}
	return n, rows.Err()
}

// prune deletes samples older than the retention window from SQLite.
func (h *History) prune() {
	if h.db == nil {
		return
	}
	cutoff := time.Now().Add(-h.retention).UnixMilli()
	if _, err := h.db.Exec(`DELETE FROM samples WHERE ts < ?`, cutoff); err != nil {
		log.Printf("history: prune failed: %v", err)
	}
}

// RunMaintenance prunes the database periodically until stop is closed.
func (h *History) RunMaintenance(stop <-chan struct{}, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			h.prune()
		}
	}
}

// ---- small helpers ----

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func ptrf(v float64) *float64  { return &v }
func itoa(v int) string        { return strconv.Itoa(v) }
func ftoa(v float64) string    { return strconv.FormatFloat(v, 'f', 1, 64) }
func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
