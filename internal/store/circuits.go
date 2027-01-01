package store

import (
	"math"
	"sort"
	"strconv"
	"time"
)

// circuitCount is the number of heating circuits (HK0–HK8) a boiler can report.
const circuitCount = 9

// CircuitSpan is a stretch of time with a known, constant pump state. Times without
// data (server off, channel missing) are covered by no span.
type CircuitSpan struct {
	From int64 `json:"from"` // unix millis
	To   int64 `json:"to"`
	On   bool  `json:"on"`
}

// CircuitRuns is the pump timeline of one heating circuit.
type CircuitRuns struct {
	Circuit int           `json:"circuit"` // 0-based
	Hours   float64       `json:"hours"`   // pump runtime in the range
	Spans   []CircuitSpan `json:"spans"`
}

// CircuitDay is one circuit's pump runtime on one calendar day.
type CircuitDay struct {
	Date     string   `json:"date"`
	Coverage float64  `json:"coverage"`
	Hours    *float64 `json:"hours,omitempty"` // nil = no data
}

// CircuitDays is the daily pump runtime of one heating circuit.
type CircuitDays struct {
	Circuit int          `json:"circuit"` // 0-based
	Days    []CircuitDay `json:"days"`
}

// CircuitRuns returns the pump timelines over [from, to] for all circuits with data.
func (h *History) CircuitRuns(from, to time.Time) []CircuitRuns {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := []CircuitRuns{}
	for c := 0; c < circuitCount; c++ {
		spans := h.circuitSpans(c, from, to)
		if len(spans) == 0 {
			continue
		}
		on, _ := spanTotals(spans)
		out = append(out, CircuitRuns{Circuit: c, Hours: round1(on.Hours()), Spans: spans})
	}
	return out
}

// CircuitDays returns the daily pump runtimes of the last `days` calendar days up to
// now (today included) for all circuits with data.
func (h *History) CircuitDays(now time.Time, days int) []CircuitDays {
	days = min(max(days, 1), 90)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	h.mu.RLock()
	defer h.mu.RUnlock()
	out := []CircuitDays{}
	for c := 0; c < circuitCount; c++ {
		cd := CircuitDays{Circuit: c, Days: make([]CircuitDay, 0, days)}
		hasData := false
		for i := days - 1; i >= 0; i-- {
			from := today.AddDate(0, 0, -i)
			to := from.AddDate(0, 0, 1)
			if to.After(now) {
				to = now
			}
			d := CircuitDay{Date: from.Format("2006-01-02")}
			if on, known := spanTotals(h.circuitSpans(c, from, to)); known > 0 {
				d.Hours = ptrf(round1(on.Hours()))
				d.Coverage = clamp01(known.Seconds() / to.Sub(from).Seconds())
				hasData = true
			}
			cd.Days = append(cd.Days, d)
		}
		if hasData {
			out = append(out, cd)
		}
	}
	return out
}

// circuitSpans merges the samples of one circuit into spans clipped to [from, to]. Each
// sample holds until the next one, at most stale(). The caller holds h.mu.
func (h *History) circuitSpans(circuit int, from, to time.Time) []CircuitSpan {
	pos := h.idx["Heizkreis "+strconv.Itoa(circuit)]
	stale := h.stale()
	// A sample shortly before the range can still reach into it.
	first := sort.Search(len(h.samples), func(i int) bool {
		return h.samples[i].T.After(from.Add(-stale))
	})
	var spans []CircuitSpan
	for i := first; i < len(h.samples) && h.samples[i].T.Before(to); i++ {
		s := h.samples[i]
		if math.IsNaN(s.V[pos]) {
			continue
		}
		start, end := s.T, s.T.Add(stale)
		if i+1 < len(h.samples) && h.samples[i+1].T.Before(end) {
			end = h.samples[i+1].T
		}
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		a, b, on := start.UnixMilli(), end.UnixMilli(), s.V[pos] > 0
		if b <= a {
			continue
		}
		if n := len(spans); n > 0 && spans[n-1].On == on && spans[n-1].To == a {
			spans[n-1].To = b
			continue
		}
		spans = append(spans, CircuitSpan{From: a, To: b, On: on})
	}
	return spans
}

// spanTotals sums the running and the known (running or not) time.
func spanTotals(spans []CircuitSpan) (on, known time.Duration) {
	for _, s := range spans {
		d := time.Duration(s.To-s.From) * time.Millisecond
		known += d
		if s.On {
			on += d
		}
	}
	return on, known
}
