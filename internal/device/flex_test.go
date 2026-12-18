package device

import "testing"

func TestClassify(t *testing.T) {
	tests := []struct {
		name, raw, typ string
		val            any
	}{
		{"Pumpe HK1", "AUS", "bool", false},
		{"Pumpe HK1", "EIN", "bool", true},
		{"Betrieb", "AUS", "string", "AUS"},
		{"Programm", "AUS", "string", "AUS"},
		{"ProgammHK0", "AUS", "string", "AUS"},
		{"ProgrammHK3", "AUS", "string", "AUS"},
		{"ProgammHK0", "0", "float", float64(0)},
		{"Kesseltemperatur", "71.5", "float", 71.5},
		{"Betrieb", "", "string", ""},
	}
	for _, tc := range tests {
		typ, val := classify(tc.name, tc.raw)
		if typ != tc.typ || val != tc.val {
			t.Errorf("classify(%q, %q) = %s %v, want %s %v", tc.name, tc.raw, typ, val, tc.typ, tc.val)
		}
	}
}
