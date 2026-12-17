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

// captureLog redirects the standard logger for the duration of a test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(flags) })
	return &buf
}

func codeOf(t *testing.T, name string, v any) string {
	t.Helper()
	for _, l := range Lines([]boiler.Value{{Name: name, Value: v}}) {
		if strings.HasSuffix(l.Key, "Code") {
			return l.Value
		}
	}
	t.Fatalf("no code line for %s=%v", name, v)
	return ""
}

func TestCodes(t *testing.T) {
	cases := []struct {
		channel string
		value   any
		want    string
	}{
		// Betrieb: text only
		{"Betrieb", "AUS", "0"},
		{"Betrieb", "START", "1"},
		{"Betrieb", "ZÜNDUNG", "2"},
		{"Betrieb", "Zündung", "2"},
		{"Betrieb", "REGELUNG", "3"},
		{"Betrieb", " regelung ", "3"},
		{"Betrieb", "NACHLAUF", "4"},
		{"Betrieb", "STÖRUNG", "5"},
		{"Betrieb", "Störung", "5"},
		// main program (PR001)
		{"Programm", "AUS", "0"},
		{"Programm", "NORMAL", "1"},
		{"Programm", "  Normal ", "1"},
		{"Programm", "WARMWASSER", "2"},
		{"Programm", "HEIZEN", "3"},
		{"Programm", "ABSENKEN", "4"},
		{"Programm", "ABSENKEN BIS", "5"},
		{"Programm", "WW Nachladen", "6"},
		{"Programm", "WW NACHLAUF", "6"},
		{"Programm", "ww nachlauf", "6"},
		{"Programm", "ROSTREINIGUNG", "7"},
		{"Programm", "HANDBETRIEB", "8"},
		{"Programm", 0.0, "0"},
		{"Programm", 8.0, "8"},
		{"Programm", "0", "0"},
		{"Programm", " 8 ", "8"},
		// circuit program (HK<n>01)
		{"ProgammHK4", "AUS", "0"},
		{"ProgammHK4", "NORMAL", "1"},
		{"ProgammHK4", "HEIZEN", "2"},
		{"ProgammHK4", "Heizen", "2"},
		{"ProgammHK4", "ABSENKEN", "3"},
		{"ProgammHK4", "absenken bis", "4"},
		{"ProgammHK0", 0.0, "0"},
		{"ProgammHK0", "0", "0"},
		{"ProgammHK0", 4.0, "4"},
		{"ProgammHK0", "4", "4"},
		{"ProgrammHK2", "HEIZEN", "2"},
	}
	for _, c := range cases {
		if got := codeOf(t, c.channel, c.value); got != c.want {
			t.Errorf("%s=%#v: code %s, want %s", c.channel, c.value, got, c.want)
		}
	}
}

func TestCodesUnknownLogged(t *testing.T) {
	cases := []struct {
		channel string
		value   any
	}{
		{"Betrieb", "WARTUNG"},
		{"Betrieb", ""},
		{"Betrieb", 3.0},
		{"Betrieb", "3"},
		{"Programm", "BLUBB"},
		{"Programm", ""},
		{"Programm", 2.5},
		{"Programm", "2.5"},
		{"Programm", 9.0},
		{"Programm", "9"},
		{"Programm", -1.0},
		{"Programm", "-1"},
		{"Programm", nil},
		{"Programm", true},
		{"ProgammHK0", "WARMWASSER"},
		{"ProgammHK0", 5.0},
		{"ProgammHK0", "5"},
		{"ProgammHK0", 1.5},
		{"ProgammHK0", ""},
	}
	for _, c := range cases {
		buf := captureLog(t)
		if got := codeOf(t, c.channel, c.value); got != "-1" {
			t.Errorf("%s=%#v: code %s, want -1", c.channel, c.value, got)
		}
		raw := Value(c.value)
		if out := buf.String(); !strings.Contains(out, c.channel) || !strings.Contains(out, "\""+raw+"\"") {
			t.Errorf("%s=%#v: log %q lacks channel and raw value", c.channel, c.value, out)
		}
	}
}

func render(ls []Line) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.Key + "=" + l.Value + "\n")
	}
	return b.String()
}

func TestLinesIssueExample(t *testing.T) {
	got := render(Lines([]boiler.Value{
		{Name: "Betrieb", Value: "REGELUNG"},
		{Name: "Programm", Value: "NORMAL"},
		{Name: "ProgammHK4", Value: "HEIZEN"},
		{Name: "ProgammHK0", Value: 0.0},
		{Name: "Betriebszeit", Value: 1234.0},
	}))
	want := "Betrieb=REGELUNG\nBetriebCode=3\n" +
		"Programm=NORMAL\nProgrammCode=1\n" +
		"ProgammHK4=HEIZEN\nProgrammHK4=HEIZEN\nProgrammHK4Code=2\n" +
		"ProgammHK0=0\nProgrammHK0=0\nProgrammHK0Code=0\n" +
		"Betriebszeit=1234\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestLinesNoDuplicates(t *testing.T) {
	// Both spellings present: no generated alias, one code, from the correctly spelled channel.
	got := render(Lines([]boiler.Value{
		{Name: "ProgammHK1", Value: "AUS"},
		{Name: "ProgrammHK1", Value: "HEIZEN"},
		{Name: "ProgrammHK2", Value: "NORMAL"},
		{Name: "ProgrammCode", Value: 7.0}, // a channel with that name wins over a generated code
		{Name: "Programm", Value: "HEIZEN"},
		{Name: "ProgammHK9", Value: "HEIZEN"},   // no such circuit
		{Name: "ProgammHK10", Value: "HEIZEN"},  // not a full key match
		{Name: "XProgammHK1", Value: "HEIZEN"},  // not a full key match
		{Name: "Betriebsart", Value: "HEIZEN"},  // unrelated
		{Name: "Betriebszeit", Value: "HEIZEN"}, // unrelated
	}))
	want := "ProgammHK1=AUS\nProgrammHK1=HEIZEN\nProgrammHK1Code=2\n" +
		"ProgrammHK2=NORMAL\nProgrammHK2Code=1\n" +
		"ProgrammCode=7\nProgramm=HEIZEN\n" +
		"ProgammHK9=HEIZEN\nProgammHK10=HEIZEN\nXProgammHK1=HEIZEN\n" +
		"Betriebsart=HEIZEN\nBetriebszeit=HEIZEN\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestLinesMissingChannels(t *testing.T) {
	ls := Lines([]boiler.Value{{Name: "Kesseltemperatur", Value: 72.5}})
	if len(ls) != 1 || ls[0] != (Line{"Kesseltemperatur", "72.5"}) {
		t.Errorf("got %v", ls)
	}
}

func TestUDPAddMatchesLines(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	u, err := NewUDP(pc.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	captureLog(t)

	vals := []boiler.Value{
		{Name: "Betrieb", Value: "REGELUNG"},
		{Name: "Programm", Value: "UNBEKANNT"},
		{Name: "ProgammHK4", Value: "HEIZEN"},
		{Name: "ProgammHK0", Value: 0.0},
	}
	// Enough filler channels to force several datagrams.
	for i := 0; i < 120; i++ {
		vals = append(vals, boiler.Value{Name: "Fuehler " + strings.Repeat("x", i%20) + string(rune('A'+i%26)), Value: float64(i)})
	}
	ts := time.Unix(1700000000, 0)
	u.Add(ts, vals)

	want := "online=1\nupdated=1700000000\n" + render(Lines(vals))
	var got strings.Builder
	buf := make([]byte, 65536)
	packets := 0
	for got.Len() < len(want) {
		pc.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, _, err := pc.ReadFrom(buf)
		if err != nil {
			t.Fatalf("read after %d packets: %v", packets, err)
		}
		packets++
		if n > udpMaxPayload {
			t.Errorf("packet %d is %d bytes", packets, n)
		}
		if n == 0 || buf[n-1] != '\n' {
			t.Errorf("packet %d does not end on a full line", packets)
		}
		got.Write(buf[:n])
	}
	if packets < 2 {
		t.Errorf("expected several datagrams, got %d", packets)
	}
	if got.String() != want {
		t.Errorf("got\n%s\nwant\n%s", got.String(), want)
	}
	for _, l := range []string{"ProgrammCode=-1\n", "ProgrammHK4=HEIZEN\n", "ProgrammHK4Code=2\n", "ProgrammHK0Code=0\n", "BetriebCode=3\n"} {
		if !strings.Contains(got.String(), l) {
			t.Errorf("UDP payload lacks %q", l)
		}
	}
}
