package config

import (
	"testing"
	"time"
)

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
