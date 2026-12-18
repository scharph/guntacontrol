// Package loxone provides the plain-text formatting the Loxone Miniserver expects and
// a UDP pusher that forwards live values to a "Virtueller UDP Eingang".
package loxone

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"guntacontrol/internal/boiler"
)

// Key turns a channel name into a stable ASCII marker for Loxone start strings, folding
// German umlauts and dropping non-alphanumerics: "Puffer oben" -> "PufferOben".
func Key(name string) string {
	repl := strings.NewReplacer(
		"ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", "ß", "ss",
	)
	var b strings.Builder
	for _, r := range repl.Replace(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Value renders a channel value as plain text Loxone can parse: numbers as-is, booleans
// as 1/0, strings verbatim.
func Value(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", x)
	}
}

// placeholders are the readings the boiler reports for a sensor or circuit that is not
// connected, by Loxone-key prefix of the °C channel they apply to.
var placeholders = []struct {
	prefix string
	vals   []float64
}{
	{"Puffer", []float64{120, -20, -100}},
	{"Warmwasser", []float64{120, -20, -100}},
	{"Zusatzwarmw", []float64{120, -20, -100}},
	{"VorlaufIst", []float64{120, -20, -100}},
	{"Raumtemp", []float64{-9}},
}

// Unconnected reports whether v is a known placeholder of a not-connected sensor
// (e.g. Puffermitte=120, Warmwasser2=-20, RaumtempHK6=-9). Ambiguous values such as
// VorlaufIst=67 are not matched; list those in Filter.Hide instead.
func Unconnected(v boiler.Value) bool {
	f, ok := v.Value.(float64)
	if !ok || v.Unit != "°C" {
		return false
	}
	key := Key(v.Name)
	for _, p := range placeholders {
		if strings.HasPrefix(key, p.prefix) {
			return slices.Contains(p.vals, f)
		}
	}
	return false
}

// Filter selects the channels left out of the Loxone output (/loxone/status, UDP).
type Filter struct {
	// Hide lists channels by old or new Loxone key or channel name (case-insensitive).
	Hide []string
	// HideUnconnected also drops channels currently reading a placeholder value.
	HideUnconnected bool
	// Keys are the final keys of the output (see Keys), so Hide also matches an
	// X-renamed key; without them only the fixed renames are known.
	Keys map[string]string
}

// Hidden reports whether v is left out of the Loxone output.
func (f Filter) Hidden(v boiler.Value) bool {
	key := Key(v.Name)
	final, ok := f.Keys[key]
	if !ok {
		final = cmp.Or(renamed[key], key)
	}
	for _, h := range f.Hide {
		if strings.EqualFold(h, key) || strings.EqualFold(h, v.Name) || strings.EqualFold(h, final) {
			return true
		}
	}
	return f.HideUnconnected && Unconnected(v)
}

// Visible returns vals without the hidden channels. Derived keys (codes, aliases)
// follow their source channel.
func (f Filter) Visible(vals []boiler.Value) []boiler.Value {
	out := make([]boiler.Value, 0, len(vals))
	for _, v := range vals {
		if !f.Hidden(v) {
			out = append(out, v)
		}
	}
	return out
}

// Health derives Loxone's online flag and data age from the last successful poll:
// age is whole seconds since lastOK (-1 if there was none yet), and online is 1 only
// if the latest poll succeeded and lastOK is no older than maxAge.
func Health(lastOK time.Time, ok bool, maxAge time.Duration, now time.Time) (online int, age int64) {
	if lastOK.IsZero() {
		return 0, -1
	}
	d := now.Sub(lastOK)
	if ok && d <= maxAge {
		online = 1
	}
	if d < 0 {
		d = 0
	}
	return online, int64(d / time.Second)
}

// UDP pushes the current channel values to a Loxone Miniserver as UDP datagrams of
// plain "Key=Value" text. It implements service.SampleSink, so the poller feeds it on
// every successful poll.
type UDP struct {
	conn   net.Conn
	filter Filter
	maxAge time.Duration
	legacy bool // also send renamed keys under their old key

	mu     sync.Mutex
	lastOK time.Time
	failed bool              // the latest poll failed
	keys   map[string]string // final keys of the last pushed poll
}

// udpMaxPayload keeps each datagram within a typical MTU; lines never straddle packets
// so every "Key=Value" marker stays intact for Loxone.
const udpMaxPayload = 1200

// NewUDP dials the Miniserver; maxAge is the data age after which online=0 is sent,
// f selects the channels left out of the push, legacy also sends renamed keys under
// their old key (see Lines).
func NewUDP(addr string, maxAge time.Duration, f Filter, legacy bool) (*UDP, error) {
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, err
	}
	return &UDP{conn: conn, maxAge: maxAge, filter: f, legacy: legacy}, nil
}

// Add pushes one poll. The pusher does not know the KPI keys of the HTTP status, so
// its keys cover the meta keys and channels only.
func (u *UDP) Add(ts time.Time, vals []boiler.Value) {
	f := u.filter
	f.Keys = Keys(vals)
	u.mu.Lock()
	u.lastOK, u.failed, u.keys = ts, false, f.Keys
	u.mu.Unlock()
	entries := append(u.health(time.Now()), Entry{"updated", strconv.FormatInt(ts.Unix(), 10)})
	u.send(append(entries, Entries(f.Visible(vals))...))
}

// Fail implements service.FailureSink: a failed poll is reported as online=0 at once,
// like the HTTP status does.
func (u *UDP) Fail(ts time.Time) {
	u.mu.Lock()
	u.failed = true
	u.mu.Unlock()
	u.send(u.health(ts))
}

// health returns the online and age entries for the last pushed poll.
func (u *UDP) health(now time.Time) []Entry {
	u.mu.Lock()
	last, ok := u.lastOK, !u.failed
	u.mu.Unlock()
	online, age := Health(last, ok, u.maxAge, now)
	return []Entry{{"online", strconv.Itoa(online)}, {"age", strconv.FormatInt(age, 10)}}
}

// send pushes entries under the final keys of the last poll.
func (u *UDP) send(entries []Entry) {
	u.mu.Lock()
	keys := u.keys
	u.mu.Unlock()
	u.flush(Lines(entries, keys, u.legacy))
}

// Watch sends online=0 and the current age every interval while no successful poll
// arrived within maxAge (or the latest one failed), so Loxone notices a stuck poller (which stops calling Add).
func (u *UDP) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if h := u.health(time.Now()); h[0].Value == "0" {
				u.send(h)
			}
		}
	}
}

// flush sends lines in datagrams of at most udpMaxPayload bytes; a line may hold
// several "\n"-joined lines (a legacy alias with its anchor) that stay together.
func (u *UDP) flush(lines []string) {
	var b strings.Builder
	send := func() {
		if b.Len() == 0 {
			return
		}
		if _, err := u.conn.Write([]byte(b.String())); err != nil {
			log.Printf("loxone-udp: send failed: %v", err)
		}
		b.Reset()
	}
	for _, ln := range lines {
		if b.Len()+len(ln)+1 > udpMaxPayload {
			send()
		}
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	send()
}
