package config

import (
	"os"
	"path/filepath"
	"slices"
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
