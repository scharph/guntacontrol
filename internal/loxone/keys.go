package loxone

import (
	"log"
	"slices"
	"strings"
	"sync"

	"guntacontrol/internal/boiler"
)

// Loxone finds "Key=\v" by the first occurrence of the text, without a line anchor, so
// a key that ends with another key (Warmwasser0 in PWarmwasser0) makes the line order
// decide which value it reads. Keys gives every key of one output a final name that is
// no suffix of another.

// MetaKeys are the status lines in front of the channels.
var MetaKeys = []string{"online", "age", "updated", "readonly"}

// renamed gives channels that end with another channel's key a fixed new name, by
// folded key (Key).
var renamed = map[string]string{
	"PWarmwasser0": "PumpeWW0",
	"PWarmwasser1": "PumpeWW1",
	"PWarmwasser2": "PumpeWW2",
}

// warned holds the key pairs whose X rename was logged, so a poll does not repeat it.
var warned sync.Map

// Keys maps every raw key of one output to its final Loxone key: MetaKeys, the keys of
// Entries(vals) and extra (KPI) keys. Pass all channels, not just the visible ones, so
// hiding a channel never changes the keys of the others. Fixed renames come first;
// then, while a key ends with another one, the longer key gets an "X" appended.
func Keys(vals []boiler.Value, extra ...string) map[string]string {
	keys := map[string]string{}
	add := func(k string) {
		if _, ok := keys[k]; !ok && k != "" {
			keys[k] = k
			if r, ok := renamed[k]; ok {
				keys[k] = r
			}
		}
	}
	for _, k := range MetaKeys {
		add(k)
	}
	for _, e := range entries(vals, func(string, ...any) {}) {
		add(e.Key)
	}
	for _, k := range extra {
		add(k)
	}
	for {
		short, long := collision(keys)
		if long == "" {
			return keys
		}
		next := long + "X"
		for taken(keys, next) {
			next += "X" // never merge into another channel's key
		}
		if _, dup := warned.LoadOrStore(short+"="+long, true); !dup {
			log.Printf("loxone: key %s ends with key %s, sending it as %s", long, short, next)
		}
		for raw, k := range keys {
			if k == long {
				keys[raw] = next
			}
		}
	}
}

// taken reports whether k is already a final key.
func taken(keys map[string]string, k string) bool {
	for _, f := range keys {
		if f == k {
			return true
		}
	}
	return false
}

// collision returns the first pair of distinct final keys where long ends with short,
// in sorted order so the result does not depend on map order.
func collision(keys map[string]string) (short, long string) {
	final := make([]string, 0, len(keys))
	for _, k := range keys {
		final = append(final, k)
	}
	slices.Sort(final)
	final = slices.Compact(final)
	for _, a := range final {
		if strings.Trim(a, "X") == "" {
			continue // appending X never resolves a key made of X only
		}
		for _, b := range final {
			if a != b && strings.HasSuffix(b, a) {
				return a, b
			}
		}
	}
	return "", ""
}

// Lines renders entries as "Key=Value" lines under their final keys (see Keys). With
// legacy, every renamed key is sent under its old key too, directly after the line of
// the key it ends with (or after its new key if that line is missing). The alias is
// joined to that line with "\n", so a UDP datagram never separates the two.
func Lines(entries []Entry, keys map[string]string, legacy bool) []string {
	out := make([]string, 0, len(entries))
	at := map[string]int{} // final key -> its line in out
	var aliases []Entry
	for _, e := range entries {
		k, ok := keys[e.Key]
		if !ok {
			k = e.Key
		}
		if _, ok := at[k]; !ok {
			at[k] = len(out)
		}
		out = append(out, k+"="+e.Value)
		if legacy && k != e.Key {
			aliases = append(aliases, e)
		}
	}
	// Shorter old keys first, so one never follows an old key that ends with it.
	slices.SortStableFunc(aliases, func(a, b Entry) int { return len(a.Key) - len(b.Key) })
	for _, a := range aliases {
		i, anchor := at[keys[a.Key]], ""
		for k, j := range at {
			if len(k) > len(anchor) && k != a.Key && strings.HasSuffix(a.Key, k) {
				i, anchor = j, k
			}
		}
		out[i] += "\n" + a.Key + "=" + a.Value
	}
	return out
}
