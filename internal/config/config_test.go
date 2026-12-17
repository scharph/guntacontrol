package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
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
