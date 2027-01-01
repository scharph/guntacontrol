package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadLoxoneHide(t *testing.T) {
	p := filepath.Join(t.TempDir(), "guntacontrol.yaml")
	yaml := "loxone:\n  hide: [Puffermitte, Warmwasser 1]\n  hideUnconnected: true\n"
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	hide, unconnected := s.LoxoneHide()
	if !slices.Equal(hide, []string{"Puffermitte", "Warmwasser 1"}) || !unconnected {
		t.Errorf("LoxoneHide() = %v, %v", hide, unconnected)
	}
}

func TestLoadLoxoneLegacyKeys(t *testing.T) {
	for yaml, want := range map[string]bool{"loxone:\n  udp: \"\"\n": false, "loxone:\n  legacyKeys: true\n": true} {
		p := filepath.Join(t.TempDir(), "guntacontrol.yaml")
		if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.LoxoneLegacyKeys(); got != want {
			t.Errorf("%q: LoxoneLegacyKeys() = %v, want %v", yaml, got, want)
		}
	}
}

func TestLoxoneMaxAge(t *testing.T) {
	c := Config{PollSeconds: 10, Device: Device{TimeoutSeconds: 8}}
	if got := c.LoxoneMaxAge(); got != 30*time.Second {
		t.Errorf("default = %v, want 3× poll interval (30s)", got)
	}
	c.Loxone.MaxAgeSeconds = 120
	if got := c.LoxoneMaxAge(); got != 2*time.Minute {
		t.Errorf("configured = %v, want 2m", got)
	}
	c.Loxone.MaxAgeSeconds = 5
	if got := c.LoxoneMaxAge(); got != 18*time.Second {
		t.Errorf("too small = %v, want poll interval + timeout (18s)", got)
	}
}

func TestCounters(t *testing.T) {
	load := func(yaml string) (*Store, error) {
		path := filepath.Join(t.TempDir(), "guntacontrol.yaml")
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	s, err := load("counters:\n  heatKWh: 12345.6\n  pelletsKg: 2500\n  starts: 4000\n  runtimeHours: 6000.5\n  backfill: true\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.Get().Counters, (Counters{HeatKWh: 12345.6, PelletsKg: 2500, Starts: 4000, RuntimeHours: 6000.5, Backfill: true}); got != want {
		t.Errorf("counters = %+v, want %+v", got, want)
	}

	s, err = load("pollSeconds: 10\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get().Counters; got != (Counters{}) {
		t.Errorf("counters without block = %+v, want zero", got)
	}

	for _, key := range []string{"heatKWh", "pelletsKg", "starts", "runtimeHours"} {
		_, err := load("counters:\n  " + key + ": -1\n")
		if err == nil || !strings.Contains(err.Error(), "counters."+key) {
			t.Errorf("negative %s: err = %v, want a counters.%s error", key, err, key)
		}
	}
}

func TestLoadLoxoneHideUnconnectedDefault(t *testing.T) {
	for yaml, want := range map[string]bool{
		"":                                    true,
		"loxone:\n  udp: \"\"\n":              true,
		"loxone:\n  hideUnconnected: false\n": false,
		"loxone:\n  hideUnconnected: true\n":  true,
	} {
		p := filepath.Join(t.TempDir(), "guntacontrol.yaml")
		if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, got := s.LoxoneHide(); got != want {
			t.Errorf("%q: hideUnconnected = %v, want %v", yaml, got, want)
		}
	}
	s, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, got := s.LoxoneHide(); !got {
		t.Error("missing file: hideUnconnected = false, want true")
	}
}

func TestOverviewHideCircuits(t *testing.T) {
	for yaml, want := range map[string][]int{
		"pollSeconds: 10\n":                  {6, 7}, // default
		"overview:\n  circuits: []\n":        {6, 7},
		"overview:\n  hideCircuits: []\n":    {},
		"overview:\n  hideCircuits: [2]\n":   {2},
		"overview:\n  circuits: [0, 1, 6]\n": {}, // explicit selection wins
	} {
		p := filepath.Join(t.TempDir(), "guntacontrol.yaml")
		if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetReadOnly(true); err != nil { // rewrites the file
			t.Fatal(err)
		}
		if s, err = Load(p); err != nil {
			t.Fatal(err)
		}
		if got := s.OverviewHideCircuits(); !slices.Equal(got, want) {
			t.Errorf("%q: OverviewHideCircuits() = %v, want %v", yaml, got, want)
		}
	}
}
