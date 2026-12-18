package loxone

import (
	"fmt"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"

	"guntacontrol/internal/boiler"
)

// Entry is one "Key=Value" line for Loxone.
type Entry struct {
	Key   string
	Value string
}

// BetriebCodes maps the boiler state (channel "Betrieb") to BetriebCode. Codes are
// stable; newly confirmed states get numbers from 6 on.
var BetriebCodes = [][]string{
	{"AUS"}, {"START"}, {"ZÜNDUNG"}, {"REGELUNG"}, {"NACHLAUF"}, {"STÖRUNG"},
}

// ProgramCodes maps the main program (channel "Programm") to ProgrammCode, matching
// the values written via PR001.
var ProgramCodes = [][]string{
	{"AUS"}, {"NORMAL"}, {"WARMWASSER"}, {"HEIZEN"}, {"ABSENKEN"}, {"ABSENKEN BIS"},
	{"WW Nachladen", "WW Nachlauf"}, {"ROSTREINIGUNG"}, {"HANDBETRIEB"},
}

// CircuitCodes maps a heating-circuit program (channel "ProgrammHK<n>") to
// ProgrammHK<n>Code, matching the values written via HK<n>01.
var CircuitCodes = [][]string{
	{"AUS"}, {"NORMAL"}, {"HEIZEN"}, {"ABSENKEN"}, {"ABSENKEN BIS"},
}

// maxCircuit is the highest heating circuit index (HK0..HK8).
const maxCircuit = 8

// Entries renders the channels as Loxone lines: every original channel, then the
// numeric codes (BetriebCode, ProgrammCode, ProgrammHK<n>Code, StoerungAktiv,
// StoerungCode) and the correctly spelled alias ProgrammHK<n> for the device's
// "ProgammHK<n>". Derived keys are only added for channels that exist and never
// duplicate an existing key. HTTP and UDP share this so both surfaces expose the same
// keys.
func Entries(vals []boiler.Value) []Entry { return entries(vals, log.Printf) }

// entries is Entries with logf reporting unknown code values.
func entries(vals []boiler.Value, logf func(string, ...any)) []Entry {
	out := make([]Entry, 0, len(vals)+4)
	raw := map[string]any{}
	for _, v := range vals {
		key := Key(v.Name)
		if key == "" {
			continue
		}
		out = append(out, Entry{key, Value(v.Value)})
		if _, ok := raw[key]; !ok {
			raw[key] = v.Value
		}
	}
	added := map[string]bool{}
	add := func(k, v string) {
		if _, ok := raw[k]; !ok && !added[k] {
			out = append(out, Entry{k, v})
			added[k] = true
		}
	}

	for n := 0; n <= maxCircuit; n++ {
		if v, ok := raw[fmt.Sprintf("ProgammHK%d", n)]; ok {
			add(fmt.Sprintf("ProgrammHK%d", n), Value(v))
		}
	}
	if v, ok := raw["Betrieb"]; ok {
		add("BetriebCode", code("Betrieb", v, BetriebCodes, false, logf))
	}
	if v, ok := raw["Programm"]; ok {
		add("ProgrammCode", code("Programm", v, ProgramCodes, true, logf))
	}
	for n := 0; n <= maxCircuit; n++ {
		// The correctly spelled channel wins over the device's "ProgammHK<n>".
		key := fmt.Sprintf("ProgrammHK%dCode", n)
		for _, ch := range []string{fmt.Sprintf("ProgrammHK%d", n), fmt.Sprintf("ProgammHK%d", n)} {
			if v, ok := raw[ch]; ok {
				add(key, code(ch, v, CircuitCodes, true, logf))
				break
			}
		}
	}
	if aktiv, faultCode := stoerung(raw); aktiv != "" {
		add("StoerungAktiv", aktiv)
		add("StoerungCode", faultCode)
	}
	return out
}

// faultNumber finds the first number in a fault text ("F 123 ..." -> 123).
var faultNumber = regexp.MustCompile(`\d+`)

// stoerung derives StoerungAktiv and StoerungCode from Stoerung0/Stoerung1: "0"/"0"
// without a fault, "1"/<n> with the first number in the first fault text that has one
// (Stoerung0 first), "1"/"-1" for a fault without a recognisable code. Empty texts and
// a numeric 0 count as no fault. Both are "" if neither channel exists.
func stoerung(raw map[string]any) (aktiv, faultCode string) {
	present, active, found := false, false, false
	for _, ch := range []string{"Stoerung0", "Stoerung1"} {
		v, ok := raw[ch]
		if !ok {
			continue
		}
		present = true
		s := strings.TrimSpace(Value(v))
		if s == "" || s == "0" {
			continue
		}
		active = true
		if found {
			continue
		}
		faultCode = "-1"
		if n, err := strconv.Atoi(faultNumber.FindString(s)); err == nil {
			faultCode, found = strconv.Itoa(n), true
		}
	}
	switch {
	case !present:
		return "", ""
	case active:
		return "1", faultCode
	}
	return "0", "0"
}

// code returns the table index for a channel value as text, or "-1" (and a logf line)
// if the value is unknown. Labels compare case-insensitively, ignoring outer spaces;
// with numeric set, integral numbers and decimal integer texts in range count too.
// A bool (a Flex "EIN"/"AUS" switch value) counts as the label "EIN"/"AUS".
func code(channel string, v any, table [][]string, numeric bool, logf func(string, ...any)) string {
	label := v
	if b, ok := v.(bool); ok {
		label = "AUS"
		if b {
			label = "EIN"
		}
	}
	if numeric {
		if n, ok := integer(v); ok && n >= 0 && n < len(table) {
			return strconv.Itoa(n)
		}
	}
	if s, ok := label.(string); ok {
		s = strings.TrimSpace(s)
		for i, labels := range table {
			for _, l := range labels {
				if strings.EqualFold(s, l) {
					return strconv.Itoa(i)
				}
			}
		}
	}
	logf("loxone: unknown value for %s: %q -> -1", channel, Value(v))
	return "-1"
}

// integer reports v as an int if it is an integral number or a decimal integer text.
func integer(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e9 {
			return int(x), true
		}
	case int:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		return n, err == nil
	}
	return 0, false
}
