package loxone

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	now := time.Unix(1700000100, 0)
	tests := []struct {
		name   string
		lastOK time.Time
		ok     bool
		maxAge time.Duration
		online int
		age    int64
	}{
		{"never polled", time.Time{}, true, 30 * time.Second, 0, -1},
		{"fresh", now.Add(-5 * time.Second), true, 30 * time.Second, 1, 5},
		{"at threshold", now.Add(-30 * time.Second), true, 30 * time.Second, 1, 30},
		{"stale", now.Add(-31 * time.Second), true, 30 * time.Second, 0, 31},
		{"frozen poller", now.Add(-time.Hour), true, 30 * time.Second, 0, 3600},
		{"last poll failed", now.Add(-5 * time.Second), false, 30 * time.Second, 0, 5},
		{"fractional seconds truncated", now.Add(-2500 * time.Millisecond), true, 30 * time.Second, 1, 2},
		{"clock skew", now.Add(time.Second), true, 30 * time.Second, 1, 0},
	}
	for _, tc := range tests {
		online, age := Health(tc.lastOK, tc.ok, tc.maxAge, now)
		if online != tc.online || age != tc.age {
			t.Errorf("%s: Health = online %d age %d, want online %d age %d", tc.name, online, age, tc.online, tc.age)
		}
	}
}

func udpPair(t *testing.T, maxAge time.Duration) (*UDP, net.PacketConn) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	u, err := NewUDP(pc.LocalAddr().String(), maxAge, Filter{}, false)
	if err != nil {
		t.Fatal(err)
	}
	return u, pc
}

func readPacket(t *testing.T, pc net.PacketConn) string {
	t.Helper()
	buf := make([]byte, 65535)
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("no datagram: %v", err)
	}
	return string(buf[:n])
}

func TestUDPAddStaleTimestampIsOffline(t *testing.T) {
	u, pc := udpPair(t, 30*time.Second)
	u.Add(time.Now().Add(-time.Minute), nil)
	got := readPacket(t, pc)
	if !strings.HasPrefix(got, "online=0\nage=60\n") && !strings.HasPrefix(got, "online=0\nage=61\n") {
		t.Errorf("stale push = %q, want online=0 and age≈60", got)
	}
}

func TestUDPWatchReportsFrozenData(t *testing.T) {
	u, pc := udpPair(t, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	u.Add(time.Now(), nil)
	if got := readPacket(t, pc); !strings.HasPrefix(got, "online=1\nage=0\n") {
		t.Fatalf("fresh push = %q", got)
	}
	go u.Watch(ctx, 20*time.Millisecond)
	// No further Add: the poller is "stuck", so Watch must report online=0.
	if got := readPacket(t, pc); got != "online=0\nage=0\n" {
		t.Errorf("watch push = %q, want online=0 age=0", got)
	}
}

func TestUDPWatchQuietWhileFresh(t *testing.T) {
	u, pc := udpPair(t, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.Add(time.Now(), nil)
	readPacket(t, pc)
	go u.Watch(ctx, 10*time.Millisecond)
	buf := make([]byte, 1500)
	pc.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if n, _, err := pc.ReadFrom(buf); err == nil {
		t.Errorf("watch sent %q although data is fresh", buf[:n])
	}
}

func TestUDPWatchBeforeFirstPoll(t *testing.T) {
	u, pc := udpPair(t, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go u.Watch(ctx, 10*time.Millisecond)
	if got := readPacket(t, pc); got != "online=0\nage=-1\n" {
		t.Errorf("watch push = %q, want online=0 age=-1", got)
	}
}

func TestUDPFailReportsOfflineImmediately(t *testing.T) {
	u, pc := udpPair(t, time.Hour)
	ok := time.Now()
	u.Add(ok, nil)
	readPacket(t, pc)
	fail := ok.Add(5 * time.Second)
	u.Fail(fail)
	// Without SetMeta: readonly=0 and no KPIs; never any channels.
	if got, want := readPacket(t, pc), "online=0\nage=5\nupdated="+strconv.FormatInt(fail.Unix(), 10)+"\nreadonly=0\n"; got != want {
		t.Errorf("fail push = %q, want %q", got, want)
	}
	u.Add(time.Now(), nil)
	if got := readPacket(t, pc); !strings.HasPrefix(got, "online=1\n") {
		t.Errorf("recovery push = %q, want online=1", got)
	}
}
