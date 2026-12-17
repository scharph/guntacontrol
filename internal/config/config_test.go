package config

import (
	"testing"
	"time"
)

func TestLoxoneMaxAge(t *testing.T) {
	c := Config{PollSeconds: 10}
	if got := c.LoxoneMaxAge(); got != 30*time.Second {
		t.Errorf("default = %v, want 3× poll = 30s", got)
	}
	c.Loxone.MaxAgeSeconds = 120
	if got := c.LoxoneMaxAge(); got != 2*time.Minute {
		t.Errorf("configured = %v, want 2m", got)
	}
}
