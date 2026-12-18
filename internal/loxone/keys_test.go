package loxone

import (
	"bufio"
	"errors"
	"io/fs"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"guntacontrol/internal/boiler"
)

// kpiKeys are the Auswertung and counter keys the api package passes as extra keys
// (internal/api/kpi.go).
var kpiKeys = []string{
	"PelletsHeute", "PelletsGestern", "WaermeHeute", "WaermeGestern", "StartsHeute",
	"StartsGestern", "LaufzeitHeute", "LaufzeitGestern", "TaktGestern",
	"TaktBewertungGestern", "HGTGestern", "Pellets7Tage", "Pellets7TageProTag",
	"Pellets7TageProHGT", "Starts7TageProTag",
	"WaermeGesamt", "PelletsGesamt", "StartsGesamt", "LaufzeitGesamt",
}

// assertNoSuffix fails if a final key is a suffix of another one, which would make
// Loxone's first-occurrence search read the wrong line.
func assertNoSuffix(t *testing.T, keys map[string]string) {
	t.Helper()
	final := map[string]bool{}
	for _, k := range keys {
		final[k] = true
	}
	for a := range final {
		for b := range final {
			if a != b && strings.HasSuffix(b, a) {
				t.Errorf("key %s ends with key %s", b, a)
			}
		}
	}
}

func warmwasser(order ...string) []boiler.Value {
	var vals []boiler.Value
	for i, n := range order {
		vals = append(vals, val(n, "°C", float64(40+i)))
	}
	return vals
}

func TestKeysPumpeWW(t *testing.T) {
	// PWarmwasser0 before Warmwasser0: the order must not matter any more.
	vals := warmwasser("PWarmwasser 0", "Warmwasser 0", "Warmwasser 1", "PWarmwasser 1", "PWarmwasser 2", "Warmwasser 2")
	keys := Keys(vals, kpiKeys...)
	for raw, want := range map[string]string{
		"PWarmwasser0": "PumpeWW0", "PWarmwasser1": "PumpeWW1", "PWarmwasser2": "PumpeWW2",
		"Warmwasser0": "Warmwasser0", "Warmwasser2": "Warmwasser2",
		"online": "online", "age": "age", "updated": "updated", "readonly": "readonly",
		"PelletsGesamt": "PelletsGesamt",
		"Pellets7Tage":  "Pellets7TageX", // ends with the meta key age
	} {
		if keys[raw] != want {
			t.Errorf("Keys[%s] = %q, want %q", raw, keys[raw], want)
		}
	}
	assertNoSuffix(t, keys)
}

func TestKeysAppendX(t *testing.T) {
	keys := Keys([]boiler.Value{val("PFoo1", "", 1.0), val("Foo1", "", 2.0)})
	if keys["Foo1"] != "Foo1" || keys["PFoo1"] != "PFoo1X" {
		t.Errorf("Foo1 -> %q, PFoo1 -> %q, want Foo1, PFoo1X", keys["Foo1"], keys["PFoo1"])
	}

	// PFoo1X would end with the channel Foo1X, so it gets another X.
	keys = Keys([]boiler.Value{val("Foo1", "", 1.0), val("PFoo1", "", 2.0), val("Foo1X", "", 3.0)})
	if keys["PFoo1"] != "PFoo1XX" || keys["Foo1X"] != "Foo1X" {
		t.Errorf("chain: PFoo1 -> %q, Foo1X -> %q, want PFoo1XX, Foo1X", keys["PFoo1"], keys["Foo1X"])
	}
	assertNoSuffix(t, keys)

	// Meta keys get no special treatment: the longer key is renamed.
	keys = Keys([]boiler.Value{val("Stage", "", 1.0)})
	if keys["Stage"] != "StageX" || keys["age"] != "age" {
		t.Errorf("Stage -> %q, age -> %q, want StageX, age", keys["Stage"], keys["age"])
	}

	// Derived keys take part too.
	keys = Keys([]boiler.Value{val("Betrieb", "", "AUS"), val("XBetriebCode", "", 1.0)})
	if keys["BetriebCode"] != "BetriebCode" || keys["XBetriebCode"] != "XBetriebCodeX" {
		t.Errorf("BetriebCode -> %q, XBetriebCode -> %q", keys["BetriebCode"], keys["XBetriebCode"])
	}
}

func TestKeysWarnOncePerPair(t *testing.T) {
	buf := captureLog(t)
	vals := []boiler.Value{val("Bar7", "", 1.0), val("PBar7", "", 2.0)}
	for i := 0; i < 3; i++ {
		Keys(vals)
	}
	if n := strings.Count(buf.String(), "key PBar7 ends with key Bar7"); n != 1 {
		t.Errorf("warning logged %d times, want once:\n%s", n, buf.String())
	}
}

func TestKeysStableWhenHidden(t *testing.T) {
	// Puffer1=120 is a placeholder; XPuffer1 keeps its X while Puffer1 is hidden.
	vals := []boiler.Value{val("Puffer 1", "°C", 120.0), val("XPuffer 1", "", 2.0)}
	for _, f := range []Filter{{Hide: []string{"Puffer1"}}, {HideUnconnected: true}} {
		f.Keys = Keys(vals)
		got := Lines(Entries(f.Visible(vals)), f.Keys, false)
		if len(got) != 1 || got[0] != "XPuffer1X=2" {
			t.Errorf("filter %+v: lines %q, want [XPuffer1X=2]", f, got)
		}
	}
}

func TestFilterHiddenRenamed(t *testing.T) {
	v := val("PWarmwasser 0", "", 1.0)
	for _, h := range []string{"PWarmwasser0", "pumpeww0", "PWarmwasser 0"} {
		if !(Filter{Hide: []string{h}}).Hidden(v) {
			t.Errorf("Hide [%s] does not hide %s", h, v.Name)
		}
	}
	vals := []boiler.Value{val("Foo1", "", 1.0), val("PFoo1", "", 2.0)}
	f := Filter{Hide: []string{"PFoo1X"}, Keys: Keys(vals)}
	if got := f.Visible(vals); len(got) != 1 || got[0].Name != "Foo1" {
		t.Errorf("Hide [PFoo1X] leaves %v", got)
	}
}

func TestLinesLegacy(t *testing.T) {
	vals := warmwasser("PWarmwasser 0", "Warmwasser 0", "PWarmwasser 1")
	keys := Keys(vals)
	entries := Entries(vals)
	if got, want := strings.Join(Lines(entries, keys, false), "|"), "PumpeWW0=40|Warmwasser0=41|PumpeWW1=42"; got != want {
		t.Errorf("lines = %s, want %s", got, want)
	}
	// The old key follows the key it ends with; without that key, its own new key.
	if got, want := strings.Join(Lines(entries, keys, true), "|"), "PumpeWW0=40|Warmwasser0=41\nPWarmwasser0=40|PumpeWW1=42\nPWarmwasser1=42"; got != want {
		t.Errorf("legacy lines = %q, want %q", got, want)
	}
}

func TestUDPLegacyAliasesStayInDatagram(t *testing.T) {
	var vals []boiler.Value
	for n := 0; n <= 2; n++ {
		vals = append(vals, val("PWarmwasser "+string(rune('0'+n)), "", 1.0))
	}
	for i := 0; i < 150; i++ {
		vals = append(vals, val("Fuellwert"+strings.Repeat("y", i), "", float64(i)))
	}
	for n := 0; n <= 2; n++ {
		vals = append(vals, val("Warmwasser "+string(rune('0'+n)), "", 50.0))
	}
	for _, legacy := range []bool{false, true} {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Skip("no UDP:", err)
		}
		u, err := NewUDP(pc.LocalAddr().String(), time.Hour, Filter{}, legacy)
		if err != nil {
			t.Fatal(err)
		}
		u.Add(time.Now(), vals)
		var packets []string
		buf := make([]byte, 65535)
		for {
			pc.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
			n, _, err := pc.ReadFrom(buf)
			if err != nil {
				break
			}
			packets = append(packets, string(buf[:n]))
		}
		pc.Close()
		if len(packets) < 2 {
			t.Fatalf("legacy=%v: expected several datagrams, got %d", legacy, len(packets))
		}
		all := strings.Join(packets, "")
		for n := 0; n <= 2; n++ {
			d := string(rune('0' + n))
			if !strings.Contains(all, "PumpeWW"+d+"=1\n") {
				t.Errorf("legacy=%v: PumpeWW%s missing", legacy, d)
			}
			alias := "\nWarmwasser" + d + "=50\nPWarmwasser" + d + "=1\n"
			found := false
			for _, p := range packets {
				found = found || strings.Contains("\n"+p, alias)
			}
			if legacy && !found {
				t.Errorf("PWarmwasser%s not directly after Warmwasser%s in one datagram:\n%q", d, d, packets)
			}
		}
		if !legacy && strings.Contains(all, "PWarmwasser") {
			t.Errorf("PWarmwasser sent without legacyKeys:\n%q", packets)
		}
	}
}

// TestKeysFixture checks the real channel list of a boiler (daqdesc.txt, lines
// "Name;Einheit") for keys Loxone cannot tell apart.
func TestKeysFixture(t *testing.T) {
	f, err := os.Open("testdata/daqdesc.txt")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no testdata/daqdesc.txt")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var vals []boiler.Value
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, unit, _ := strings.Cut(sc.Text(), ";")
		if strings.TrimSpace(name) != "" {
			vals = append(vals, val(name, strings.TrimSpace(unit), 0.0))
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	assertNoSuffix(t, Keys(vals, kpiKeys...))
}
