// Package loxone provides the plain-text formatting the Loxone Miniserver expects and
// a UDP pusher that forwards live values to a "Virtueller UDP Eingang".
package loxone

import (
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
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
	// Hide lists channels by Loxone key or channel name (case-insensitive).
	Hide []string
	// HideUnconnected also drops channels currently reading a placeholder value.
	HideUnconnected bool
}

// Hidden reports whether v is left out of the Loxone output.
func (f Filter) Hidden(v boiler.Value) bool {
	key := Key(v.Name)
	for _, h := range f.Hide {
		if strings.EqualFold(h, key) || strings.EqualFold(h, v.Name) {
			return true
		}
	}
	return f.HideUnconnected && Unconnected(v)
}

// UDP pushes the current channel values to a Loxone Miniserver as UDP datagrams of
// plain "Key=Value" text. It implements service.SampleSink, so the poller feeds it on
// every successful poll.
type UDP struct {
	conn   net.Conn
	filter Filter
}

// udpMaxPayload keeps each datagram within a typical MTU; lines never straddle packets
// so every "Key=Value" marker stays intact for Loxone.
const udpMaxPayload = 1200

func NewUDP(addr string, f Filter) (*UDP, error) {
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, err
	}
	return &UDP{conn: conn, filter: f}, nil
}

func (u *UDP) Add(ts time.Time, vals []boiler.Value) {
	lines := make([]string, 0, len(vals)+2)
	lines = append(lines, "online=1")
	lines = append(lines, "updated="+strconv.FormatInt(ts.Unix(), 10))
	for _, v := range vals {
		key := Key(v.Name)
		if key == "" || u.filter.Hidden(v) {
			continue
		}
		lines = append(lines, key+"="+Value(v.Value))
	}
	u.flush(lines)
}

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
