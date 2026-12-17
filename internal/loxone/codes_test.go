package loxone

import (
	"bytes"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
)

// captureLog redirects the standard logger for the duration of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })
	return &buf
}

func entryMap(es []Entry) map[string]string {
	m := map[string]string{}
	for _, e := range es {
		m[e.Key] = e.Value
	}
	return m
}

func TestCodes(t *testing.T) {
	tests := []struct {
		channel string
		raw     any
		key     string
		want    string
	}{
		// Betrieb: labels only
		{"Betrieb", "AUS", "BetriebCode", "0"},
		{"Betrieb", "START", "BetriebCode", "1"},
		{"Betrieb", "ZÜNDUNG", "BetriebCode", "2"},
		{"Betrieb", "REGELUNG", "BetriebCode", "3"},
		{"Betrieb", "NACHLAUF", "BetriebCode", "4"},
		{"Betrieb", "STÖRUNG", "BetriebCode", "5"},
		{"Betrieb", "  Zündung ", "BetriebCode", "2"},
		{"Betrieb", "störung", "BetriebCode", "5"},
		{"Betrieb", "3", "BetriebCode", "-1"},
		{"Betrieb", float64(3), "BetriebCode", "-1"},
		{"Betrieb", "BRENNT", "BetriebCode", "-1"},
		// Programm (PR001)
		{"Programm", "AUS", "ProgrammCode", "0"},
		{"Programm", "NORMAL", "ProgrammCode", "1"},
		{"Programm", "WARMWASSER", "ProgrammCode", "2"},
		{"Programm", "HEIZEN", "ProgrammCode", "3"},
		{"Programm", "ABSENKEN", "ProgrammCode", "4"},
		{"Programm", "ABSENKEN BIS", "ProgrammCode", "5"},
		{"Programm", "WW Nachladen", "ProgrammCode", "6"},
		{"Programm", "WW NACHLAUF", "ProgrammCode", "6"},
		{"Programm", "ROSTREINIGUNG", "ProgrammCode", "7"},
		{"Programm", "HANDBETRIEB", "ProgrammCode", "8"},
		{"Programm", " absenken bis ", "ProgrammCode", "5"},
		{"Programm", float64(0), "ProgrammCode", "0"},
		{"Programm", float64(8), "ProgrammCode", "8"},
		{"Programm", "0", "ProgrammCode", "0"},
		{"Programm", " 8 ", "ProgrammCode", "8"},
		{"Programm", float64(9), "ProgrammCode", "-1"},
		{"Programm", "9", "ProgrammCode", "-1"},
		{"Programm", float64(-1), "ProgrammCode", "-1"},
		{"Programm", float64(1.5), "ProgrammCode", "-1"},
		{"Programm", "1.5", "ProgrammCode", "-1"},
		{"Programm", "", "ProgrammCode", "-1"},
		{"Programm", "PARTY", "ProgrammCode", "-1"},
		// Heizkreis (HK<n>01)
		{"ProgrammHK2", "AUS", "ProgrammHK2Code", "0"},
		{"ProgrammHK2", "NORMAL", "ProgrammHK2Code", "1"},
		{"ProgrammHK2", "HEIZEN", "ProgrammHK2Code", "2"},
		{"ProgrammHK2", "ABSENKEN", "ProgrammHK2Code", "3"},
		{"ProgrammHK2", "ABSENKEN BIS", "ProgrammHK2Code", "4"},
		{"ProgrammHK2", " heizen", "ProgrammHK2Code", "2"},
		{"ProgammHK0", float64(0), "ProgrammHK0Code", "0"},
		{"ProgammHK0", "0", "ProgrammHK0Code", "0"},
		{"ProgammHK8", float64(4), "ProgrammHK8Code", "4"},
		{"ProgammHK8", "4", "ProgrammHK8Code", "4"},
		{"ProgammHK1", float64(5), "ProgrammHK1Code", "-1"},
		{"ProgammHK1", "5", "ProgrammHK1Code", "-1"},
		{"ProgammHK1", "WARMWASSER", "ProgrammHK1Code", "-1"},
		{"ProgammHK1", float64(2.5), "ProgrammHK1Code", "-1"},
		{"ProgammHK1", "", "ProgrammHK1Code", "-1"},
	}
	for _, tc := range tests {
		buf := captureLog(t)
		got := entryMap(Entries([]boiler.Value{{Name: tc.channel, Value: tc.raw}}))
		if got[tc.key] != tc.want {
			t.Errorf("%s=%v: %s=%q, want %q", tc.channel, tc.raw, tc.key, got[tc.key], tc.want)
		}
		logged := buf.String()
		if tc.want == "-1" {
			if !strings.Contains(logged, tc.channel+":") || !strings.Contains(logged, `"`+Value(tc.raw)+`"`) {
				t.Errorf("%s=%v: log %q lacks channel and raw value", tc.channel, tc.raw, logged)
			}
		} else if logged != "" {
			t.Errorf("%s=%v: unexpected log %q", tc.channel, tc.raw, logged)
		}
	}
}

func TestEntriesIssueExample(t *testing.T) {
	got := Entries([]boiler.Value{
		{Name: "Betrieb", Value: "REGELUNG"},
		{Name: "Programm", Value: "NORMAL"},
		{Name: "ProgammHK4", Value: "HEIZEN"},
		{Name: "ProgammHK0", Value: float64(0)},
		{Name: "Betriebszeit", Value: float64(1234)},
	})
	want := []Entry{
		{"Betrieb", "REGELUNG"},
		{"Programm", "NORMAL"},
		{"ProgammHK4", "HEIZEN"},
		{"ProgammHK0", "0"},
		{"Betriebszeit", "1234"},
		{"ProgrammHK0", "0"},
		{"ProgrammHK4", "HEIZEN"},
		{"BetriebCode", "3"},
		{"ProgrammCode", "1"},
		{"ProgrammHK0Code", "0"},
		{"ProgrammHK4Code", "2"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestEntriesNoDuplicatesOrForeignKeys(t *testing.T) {
	captureLog(t)
	// Both spellings for HK1: the correct one wins and is not duplicated.
	got := Entries([]boiler.Value{
		{Name: "ProgammHK1", Value: "ABSENKEN"},
		{Name: "ProgrammHK1", Value: "HEIZEN"},
		{Name: "ProgrammHK2", Value: "AUS"},
		{Name: "Betriebszeit", Value: float64(1)},
		{Name: "ProgammHK9", Value: "HEIZEN"},
		{Name: "XProgammHK3", Value: "HEIZEN"},
		{Name: "BetriebCode", Value: float64(42)},
	})
	seen := map[string]int{}
	for _, e := range got {
		seen[e.Key]++
	}
	for k, n := range seen {
		if n > 1 {
			t.Errorf("key %s emitted %d times", k, n)
		}
	}
	m := entryMap(got)
	if m["ProgrammHK1"] != "HEIZEN" || m["ProgrammHK1Code"] != "2" {
		t.Errorf("HK1: %v", m)
	}
	if m["ProgrammHK2Code"] != "0" {
		t.Errorf("HK2 code: %q", m["ProgrammHK2Code"])
	}
	if m["BetriebCode"] != "42" {
		t.Errorf("existing BetriebCode overwritten: %q", m["BetriebCode"])
	}
	want := map[string]bool{
		"ProgammHK1": true, "ProgrammHK1": true, "ProgrammHK2": true, "Betriebszeit": true,
		"ProgammHK9": true, "XProgammHK3": true, "BetriebCode": true,
		"ProgrammHK1Code": true, "ProgrammHK2Code": true,
	}
	for k := range seen {
		if !want[k] {
			t.Errorf("unexpected key %s", k)
		}
	}
	for k := range want {
		if seen[k] == 0 {
			t.Errorf("missing key %s", k)
		}
	}
	if len(Entries(nil)) != 0 {
		t.Error("no channels must yield no entries")
	}
}

func TestUDPAddSendsEntries(t *testing.T) {
	buf := captureLog(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	u, err := NewUDP(pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	vals := []boiler.Value{
		{Name: "Betrieb", Value: "REGELUNG"},
		{Name: "Programm", Value: "PARTY"},
		{Name: "ProgammHK4", Value: "HEIZEN"},
		{Name: "ProgammHK0", Value: float64(0)},
	}
	// Enough filler to force several datagrams.
	for i := 0; i < 150; i++ {
		vals = append(vals, boiler.Value{Name: "Fuellwert" + strings.Repeat("x", i%7) + string(rune('A'+i%26)) + strings.Repeat("y", i/26), Value: float64(i)})
	}
	u.Add(time.Unix(1700000000, 0), vals)

	var lines []string
	packets := 0
	pkt := make([]byte, 65535)
	for {
		pc.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		n, _, err := pc.ReadFrom(pkt)
		if err != nil {
			break
		}
		packets++
		if n > udpMaxPayload {
			t.Errorf("datagram of %d bytes exceeds %d", n, udpMaxPayload)
		}
		if pkt[n-1] != '\n' {
			t.Errorf("datagram does not end on a line boundary")
		}
		lines = append(lines, strings.Split(strings.TrimSuffix(string(pkt[:n]), "\n"), "\n")...)
	}
	if packets < 2 {
		t.Fatalf("expected several datagrams, got %d", packets)
	}
	want := []string{"online=1", "updated=1700000000"}
	for _, e := range Entries(vals) {
		want = append(want, e.Key+"="+e.Value)
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("UDP lines differ from Entries:\n got %v\nwant %v", lines, want)
	}
	for _, l := range []string{"BetriebCode=3", "ProgrammCode=-1", "ProgrammHK4=HEIZEN", "ProgrammHK4Code=2", "ProgrammHK0=0", "ProgrammHK0Code=0"} {
		if !strings.Contains("\n"+strings.Join(lines, "\n")+"\n", "\n"+l+"\n") {
			t.Errorf("UDP lacks %s", l)
		}
	}
	if !strings.Contains(buf.String(), `Programm: "PARTY"`) {
		t.Errorf("missing log for unknown program: %q", buf.String())
	}
}
