package loxone

import (
	"log"
	"strconv"
	"strings"

	"guntacontrol/internal/boiler"
)

// Line is one "Key=Value" line as served to Loxone.
type Line struct {
	Key, Value string
}

// Fixed numeric codes, because a Loxone input with "Key=\v" only reads numbers. Program
// codes match the values written via PR001 and HK<n>01.
var (
	betriebCodes = map[string]int{
		"AUS": 0, "START": 1, "ZÜNDUNG": 2, "REGELUNG": 3, "NACHLAUF": 4, "STÖRUNG": 5,
	}
	programCodes = map[string]int{
		"AUS": 0, "NORMAL": 1, "WARMWASSER": 2, "HEIZEN": 3, "ABSENKEN": 4,
		"ABSENKEN BIS": 5, "WW NACHLADEN": 6, "WW NACHLAUF": 6, "ROSTREINIGUNG": 7,
		"HANDBETRIEB": 8,
	}
	circuitCodes = map[string]int{
		"AUS": 0, "NORMAL": 1, "HEIZEN": 2, "ABSENKEN": 3, "ABSENKEN BIS": 4,
	}
)

// Lines turns channel values into Loxone lines: every channel as Key=Value, followed by
// BetriebCode, ProgrammCode and ProgrammHK<n>Code for those channels and a correctly
// spelled ProgrammHK<n> alias for the boiler's "ProgammHK<n>". Generated keys never
// repeat an existing one; a correctly spelled HK channel wins for its code.
func Lines(vals []boiler.Value) []Line {
	present := map[string]bool{}
	for _, v := range vals {
		present[Key(v.Name)] = true
	}
	out := make([]Line, 0, len(vals)+8)
	add := func(key, val string) {
		if !present[key] {
			present[key] = true
			out = append(out, Line{key, val})
		}
	}
	for _, v := range vals {
		key := Key(v.Name)
		if key == "" {
			continue
		}
		raw := Value(v.Value)
		out = append(out, Line{key, raw})
		switch {
		case key == "Betrieb":
			add("BetriebCode", code(key, v.Value, betriebCodes, -1))
		case key == "Programm":
			add("ProgrammCode", code(key, v.Value, programCodes, 8))
		default:
			n, ok := circuit(key)
			if !ok {
				continue
			}
			canon := "ProgrammHK" + n
			if key != canon {
				if present[canon] {
					continue // the correctly spelled channel provides alias and code
				}
				add(canon, raw)
			}
			add(canon+"Code", code(key, v.Value, circuitCodes, 4))
		}
	}
	return out
}

// circuit reports the circuit digit for "ProgammHK<n>"/"ProgrammHK<n>" with n in 0..8.
func circuit(key string) (string, bool) {
	for _, p := range []string{"ProgammHK", "ProgrammHK"} {
		if len(key) == len(p)+1 && strings.HasPrefix(key, p) && key[len(p)] >= '0' && key[len(p)] <= '8' {
			return key[len(p):], true
		}
	}
	return "", false
}

// code maps a channel value to its numeric code: a known label (case and outer spaces
// ignored) or, if hi >= 0, an integer 0..hi given as number or decimal text. Anything
// else yields -1 and is logged so new device labels show up.
func code(key string, v any, names map[string]int, hi int) string {
	n := -1
	switch x := v.(type) {
	case float64:
		if hi >= 0 && x >= 0 && x <= float64(hi) && x == float64(int(x)) {
			n = int(x)
		}
	case string:
		s := strings.ToUpper(strings.TrimSpace(x))
		if c, ok := names[s]; ok {
			n = c
		} else if i, err := strconv.Atoi(s); err == nil && hi >= 0 && i >= 0 && i <= hi && s[0] != '+' {
			n = i
		}
	}
	if n < 0 {
		log.Printf("loxone: unbekannter Wert für %s: %q -> -1", key, Value(v))
		return "-1"
	}
	return Value(float64(n))
}
