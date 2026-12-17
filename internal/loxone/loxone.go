// Package loxone provides the plain-text formatting the Loxone Miniserver expects and
// a UDP pusher that forwards live values to a "Virtueller UDP Eingang".
package loxone

import (
	"context"
	"fmt"
	"log"
	"net"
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

// Health derives Loxone's status from a poller snapshot: age is the whole seconds since
// the last successful poll (-1 if there was none yet), and online is 1 only if the
// latest poll succeeded and the data is at most maxAge old — so a hung poller with
// frozen values reads as offline.
func Health(snap boiler.Snapshot, now time.Time, maxAge time.Duration) (online int, age int64) {
	if snap.LastOK.IsZero() {
		return 0, -1
	}
	d := max(now.Sub(snap.LastOK), 0)
	if snap.Err == "" && d <= maxAge {
		online = 1
	}
	return online, int64(d / time.Second)
}

// UDP pushes the current channel values to a Loxone Miniserver as UDP datagrams of
// plain "Key=Value" text. Run sends the poller's snapshot on a fixed interval, so the
// Miniserver keeps receiving online/age even when polling fails or hangs.
type UDP struct {
	conn   net.Conn
	maxAge time.Duration
}

// udpMaxPayload keeps each datagram within a typical MTU; lines never straddle packets
// so every "Key=Value" marker stays intact for Loxone.
const udpMaxPayload = 1200

// NewUDP dials addr; maxAge is the data age after which online=0 is sent.
func NewUDP(addr string, maxAge time.Duration) (*UDP, error) {
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, err
	}
	return &UDP{conn: conn, maxAge: maxAge}, nil
}

// Run pushes snap() every interval until ctx is cancelled.
func (u *UDP) Run(ctx context.Context, interval time.Duration, snap func() boiler.Snapshot) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			u.Push(snap(), now)
		}
	}
}

// Push sends one snapshot with its online/age status as of now.
func (u *UDP) Push(snap boiler.Snapshot, now time.Time) {
	online, age := Health(snap, now, u.maxAge)
	lines := make([]string, 0, len(snap.Values)+3)
	lines = append(lines, "online="+strconv.Itoa(online))
	lines = append(lines, "age="+strconv.FormatInt(age, 10))
	lines = append(lines, "updated="+strconv.FormatInt(snap.Updated.Unix(), 10))
	for _, v := range snap.Values {
		key := Key(v.Name)
		if key == "" {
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
