package loxone

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
)

func TestHealth(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	maxAge := 30 * time.Second
	cases := []struct {
		name       string
		snap       boiler.Snapshot
		wantOnline int
		wantAge    int64
	}{
		{"never polled", boiler.Snapshot{}, 0, -1},
		{"never succeeded", boiler.Snapshot{Updated: now, Err: "timeout"}, 0, -1},
		{"fresh", boiler.Snapshot{Updated: now.Add(-5 * time.Second), LastOK: now.Add(-5 * time.Second)}, 1, 5},
		{"at threshold", boiler.Snapshot{Updated: now.Add(-maxAge), LastOK: now.Add(-maxAge)}, 1, 30},
		{"frozen", boiler.Snapshot{Updated: now.Add(-31 * time.Second), LastOK: now.Add(-31 * time.Second)}, 0, 31},
		{"last poll failed", boiler.Snapshot{Updated: now, Err: "timeout", LastOK: now.Add(-10 * time.Second)}, 0, 10},
		{"clock skew", boiler.Snapshot{Updated: now.Add(time.Second), LastOK: now.Add(time.Second)}, 1, 0},
	}
	for _, c := range cases {
		online, age := Health(c.snap, now, maxAge)
		if online != c.wantOnline || age != c.wantAge {
			t.Errorf("%s: got online=%d age=%d, want online=%d age=%d", c.name, online, age, c.wantOnline, c.wantAge)
		}
	}
}

func TestUDPPushReportsStaleData(t *testing.T) {
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	u, err := NewUDP(ln.LocalAddr().String(), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_000_000, 0)
	last := now.Add(-time.Minute)
	u.Push(boiler.Snapshot{Updated: last, LastOK: last, Values: []boiler.Value{{Name: "Puffer oben", Value: 55.1}}}, now)

	buf := make([]byte, 2048)
	ln.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := ln.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	got := string(buf[:n])
	for _, want := range []string{"online=0\n", "age=60\n", "updated=999940\n", "Pufferoben=55.1\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("datagram %q lacks %q", got, want)
		}
	}
}

func TestUDPRunPushesUntilCancelled(t *testing.T) {
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	u, err := NewUDP(ln.LocalAddr().String(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		u.Run(ctx, 10*time.Millisecond, func() boiler.Snapshot { return boiler.Snapshot{} })
		close(done)
	}()

	buf := make([]byte, 2048)
	ln.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := ln.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(buf[:n]); !strings.Contains(got, "online=0\n") || !strings.Contains(got, "age=-1\n") {
		t.Errorf("never-polled push = %q, want online=0 and age=-1", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}
