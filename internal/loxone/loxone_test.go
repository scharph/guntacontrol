package loxone

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
)

func val(name, unit string, v any) boiler.Value {
	return boiler.Value{Name: name, Unit: unit, Value: v}
}

func TestUnconnected(t *testing.T) {
	cases := []struct {
		v    boiler.Value
		want bool
	}{
		{val("Puffer mitte", "°C", 120.0), true},
		{val("Warmwasser 1", "°C", 120.0), true},
		{val("Warmwasser 2", "°C", -20.0), true},
		{val("Puffer T5", "°C", -100.0), true},
		{val("Raumtemp HK 6", "°C", -9.0), true},
		{val("Vorlauf Ist 7", "°C", -20.0), true},
		{val("Zusatzwarmw 0", "°C", 120.0), true},
		// real readings and ambiguous values stay
		{val("Puffer mitte", "°C", 54.3), false},
		{val("Vorlauf Ist 0", "°C", 67.0), false},
		// other channel types never count as placeholders
		{val("Aussentemperatur", "°C", -20.0), false},
		{val("Rauchgastemperatur", "°C", 120.0), false},
		{val("Pufferladung", "%", -20.0), false},
		{val("Warmwasser 1", "°C", "120"), false},
	}
	for _, c := range cases {
		if got := Unconnected(c.v); got != c.want {
			t.Errorf("Unconnected(%s=%v) = %v, want %v", c.v.Name, c.v.Value, got, c.want)
		}
	}
}

func TestFilterHidden(t *testing.T) {
	f := Filter{Hide: []string{"puffermitte", "Warmwasser 2"}}
	if !f.Hidden(val("Puffer mitte", "°C", 50.0)) {
		t.Error("hide by Loxone key (case-insensitive) failed")
	}
	if !f.Hidden(val("Warmwasser 2", "°C", 50.0)) {
		t.Error("hide by channel name failed")
	}
	if f.Hidden(val("Warmwasser 1", "°C", 120.0)) {
		t.Error("placeholder hidden without hideUnconnected")
	}
	f.HideUnconnected = true
	if !f.Hidden(val("Warmwasser 1", "°C", 120.0)) {
		t.Error("placeholder not hidden with hideUnconnected")
	}
	if (Filter{}).Hidden(val("Puffer mitte", "°C", 120.0)) {
		t.Error("zero filter must hide nothing")
	}
}

func TestUDPSkipsHidden(t *testing.T) {
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP:", err)
	}
	defer ln.Close()
	u, err := NewUDP(ln.LocalAddr().String(), time.Hour, Filter{Hide: []string{"Kesseltemperatur"}, HideUnconnected: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Now()
	u.Add(ts, []boiler.Value{
		val("Kesseltemperatur", "°C", 70.0),
		val("Puffer mitte", "°C", 120.0),
		val("Puffer oben", "°C", 60.0),
	})
	buf := make([]byte, 2048)
	_ = ln.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := ln.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(buf[:n]), "online=1\nage=0\nupdated="+strconv.FormatInt(ts.Unix(), 10)+"\nreadonly=0\nPufferoben=60\n"; got != want {
		t.Errorf("payload = %q, want %q", got, want)
	}
	if strings.Contains(string(buf[:n]), "Puffermitte") {
		t.Error("placeholder sent")
	}
}

func TestStatusEntries(t *testing.T) {
	st := Status{
		Online: 1, Age: 4, Updated: time.Unix(1792589360, 0), ReadOnly: true,
		Values: []boiler.Value{val("Betrieb", "", "REGELUNG"), val("Puffer oben", "°C", 55.1)},
		KPIs:   []Entry{{"PelletsHeute", "3.2"}},
	}
	var got []string
	for _, e := range StatusEntries(st) {
		got = append(got, e.Key+"="+e.Value)
	}
	want := "online=1 age=4 updated=1792589360 readonly=1 Betrieb=REGELUNG Pufferoben=55.1 BetriebCode=3 PelletsHeute=3.2"
	if strings.Join(got, " ") != want {
		t.Errorf("StatusEntries = %q, want %q", strings.Join(got, " "), want)
	}
	st.ReadOnly = false
	if e := StatusEntries(st)[3]; e != (Entry{"readonly", "0"}) {
		t.Errorf("readonly entry = %v, want readonly=0", e)
	}
}

func TestUDPMeta(t *testing.T) {
	u, pc := udpPair(t, time.Hour)
	u.SetMeta(func() (bool, []Entry) { return true, []Entry{{"PelletsHeute", "3.2"}, {"WaermeGesamt", "100"}} })
	ok := time.Now()
	u.Add(ok, []boiler.Value{val("Puffer oben", "°C", 60.0)})
	if got, want := readPacket(t, pc), "online=1\nage=0\nupdated="+strconv.FormatInt(ok.Unix(), 10)+
		"\nreadonly=1\nPufferoben=60\nPelletsHeute=3.2\nWaermeGesamt=100\n"; got != want {
		t.Errorf("push = %q, want %q", got, want)
	}
	fail := ok.Add(5 * time.Second)
	u.Fail(fail)
	if got, want := readPacket(t, pc), "online=0\nage=5\nupdated="+strconv.FormatInt(fail.Unix(), 10)+
		"\nreadonly=1\nPelletsHeute=3.2\nWaermeGesamt=100\n"; got != want {
		t.Errorf("fail push = %q, want %q", got, want)
	}
}

func TestAmbiguous(t *testing.T) {
	got := Ambiguous([]boiler.Value{
		val("Vorlauf Ist 0", "°C", 45.5),
		val("Vorlauf Ist 3", "°C", 67.0),
		val("Kesseltemperatur", "°C", 67.0),
		val("Vorlauf Ist 4", "°C", 67.0),
		val("Vorlauf Ist 5", "°C", 120.0), // placeholder: Unconnected's job
		val("Vorlauf Ist 6", "°C", 120.0),
		val("Vorlauf Ist 7", "", 66.0),
		val("Vorlauf Ist 8", "°C", 66.0),
	})
	if strings.Join(got, ",") != "Vorlauf Ist 3,Vorlauf Ist 4" {
		t.Errorf("Ambiguous = %q", got)
	}
}
