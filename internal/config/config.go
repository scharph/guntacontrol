// Package config loads and saves the server configuration (a YAML file that is
// also editable from the web UI, mirroring heliocontrol's layout).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Device describes how to reach the Guntamatic Biostar Flex on the local network.
type Device struct {
	// Host is the boiler's IP or hostname.
	Host string `yaml:"host" json:"host"`
	// Key is the optional read key. Reads are open on the Flex, so this is usually
	// empty; it is only sent if a firmware variant gates reads. Never serialised to JSON.
	Key string `yaml:"key" json:"-"`
	// WriteKey is the Level-1 key required for control/write requests (/ext/parset.cgi).
	// Never serialised to JSON so the API can never leak it to the browser.
	WriteKey string `yaml:"writeKey" json:"-"`
	// TimeoutSeconds is the per-request timeout to the boiler.
	TimeoutSeconds int `yaml:"timeoutSeconds" json:"timeoutSeconds"`
}

// Loxone configures the optional UDP push to a Loxone Miniserver.
type Loxone struct {
	// UDP is the Miniserver target as host:port (e.g. 192.168.0.10:7000); empty = off.
	UDP string `yaml:"udp" json:"udp"`
	// Hide lists channels (Loxone key or channel name) left out of /loxone/status and
	// the UDP push, e.g. [Puffermitte, Warmwasser1].
	Hide []string `yaml:"hide" json:"hide"`
	// HideUnconnected also leaves out channels that currently report the boiler's
	// placeholder for a not-connected sensor (e.g. 120, -20, -100, -9 °C). Default: true.
	HideUnconnected bool `yaml:"hideUnconnected" json:"hideUnconnected"`
	// MaxAgeSeconds is how old the last successful poll may be before Loxone sees
	// online=0; 0 = 3× pollSeconds. Never below pollSeconds + device timeout.
	MaxAgeSeconds int `yaml:"maxAgeSeconds" json:"maxAgeSeconds"`
	// LegacyKeys also sends renamed keys under their old name (e.g. PWarmwasser0 next to
	// PumpeWW0) in /loxone/status and the UDP push, for a migration period. Risky: the
	// old keys end with other keys, so Loxone relies on the line order.
	LegacyKeys bool `yaml:"legacyKeys" json:"legacyKeys"`
}

// defaultHideCircuits are the circuits not needed on the dashboard (HK6, HK7).
var defaultHideCircuits = []int{6, 7}

// Overview configures the dashboard (start page).
type Overview struct {
	// Circuits selects which heating circuits (0-based) are shown on the dashboard.
	// Empty/unset shows all heating circuits.
	Circuits []int `yaml:"circuits" json:"circuits"`
	// HideCircuits leaves circuits out of the dashboard only; the other pages keep them.
	// Unset = defaultHideCircuits, an empty list hides none. Circuits wins if it is set.
	HideCircuits []int `yaml:"hideCircuits" json:"hideCircuits"`
}

// Pellets parameterises the pellet-consumption estimate on the Auswertung page:
// heat output = Leistung % × NominalKW over time, fuel = output / Efficiency, and
// pellets = fuel / KWhPerKg.
type Pellets struct {
	// NominalKW is the boiler's rated output (Biostar Flex 23 = 23 kW).
	NominalKW float64 `yaml:"nominalKW" json:"nominalKW"`
	// Efficiency is the assumed seasonal boiler efficiency (0–1).
	Efficiency float64 `yaml:"efficiency" json:"efficiency"`
	// KWhPerKg is the pellets' calorific value (ENplus A1 ≈ 4.8 kWh/kg).
	KWhPerKg float64 `yaml:"kwhPerKg" json:"kwhPerKg"`
}

// Counters are the start values of the running counters (Loxone WaermeGesamt etc.),
// added to what guntacontrol has counted itself. Read once at start.
type Counters struct {
	HeatKWh      float64 `yaml:"heatKWh" json:"heatKWh"`
	PelletsKg    float64 `yaml:"pelletsKg" json:"pelletsKg"`
	Starts       int     `yaml:"starts" json:"starts"`
	RuntimeHours float64 `yaml:"runtimeHours" json:"runtimeHours"`
	// Backfill computes the counters once from the stored history when the counters
	// table is empty (first start), instead of counting from zero.
	Backfill bool `yaml:"backfill" json:"backfill"`
}

type Config struct {
	Listen  string `yaml:"listen" json:"listen"`   // HTTP address of the UI and API
	DataDir string `yaml:"dataDir" json:"dataDir"` // SQLite history + audit database
	Device  Device `yaml:"device" json:"device"`
	// PollSeconds is the live refresh interval (minimum 5).
	PollSeconds int `yaml:"pollSeconds" json:"pollSeconds"`
	// RetentionDays is how long history samples are kept (default 35).
	RetentionDays int `yaml:"retentionDays" json:"retentionDays"`
	// AllowWrite is the master capability: when false, control is impossible and the
	// read-only toggle can never be disabled. It is not editable from the UI.
	AllowWrite bool `yaml:"allowWrite" json:"allowWrite"`
	// ReadOnly is the user-facing write protection ("Schreibschutz"); UI-editable and
	// persisted back to this file. Default: true (safe).
	ReadOnly *bool    `yaml:"readOnly" json:"readOnly"`
	Loxone   Loxone   `yaml:"loxone" json:"loxone"`
	Overview Overview `yaml:"overview" json:"overview"`
	Pellets  Pellets  `yaml:"pellets" json:"pellets"`
	Counters Counters `yaml:"counters" json:"counters"`
}

func (c *Config) applyDefaults() {
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if c.Device.Host == "" {
		c.Device.Host = "192.168.0.69"
	}
	if c.Device.TimeoutSeconds <= 0 {
		c.Device.TimeoutSeconds = 8
	}
	if c.PollSeconds < 5 {
		c.PollSeconds = 10
	}
	if c.RetentionDays <= 0 {
		c.RetentionDays = 35
	}
	if c.ReadOnly == nil {
		on := true
		c.ReadOnly = &on
	}
	if c.Pellets.NominalKW <= 0 {
		c.Pellets.NominalKW = 23
	}
	if c.Pellets.Efficiency <= 0 || c.Pellets.Efficiency > 1 {
		c.Pellets.Efficiency = 0.9
	}
	if c.Pellets.KWhPerKg <= 0 {
		c.Pellets.KWhPerKg = 4.8
	}
	// Overview.Circuits is left as-is: nil/empty means "show all heating circuits".
	if c.Overview.HideCircuits == nil {
		c.Overview.HideCircuits = slices.Clone(defaultHideCircuits)
	}
}

// PollInterval is PollSeconds as a duration.
func (c Config) PollInterval() time.Duration { return time.Duration(c.PollSeconds) * time.Second }

// LoxoneMaxAge is the data age after which Loxone reports online=0
// (loxone.maxAgeSeconds, default 3× the poll interval). It is at least one poll
// interval plus the boiler timeout, so a healthy poller never flaps to online=0.
func (c Config) LoxoneMaxAge() time.Duration {
	d := 3 * c.PollInterval()
	if c.Loxone.MaxAgeSeconds > 0 {
		d = time.Duration(c.Loxone.MaxAgeSeconds) * time.Second
	}
	if min := c.PollInterval() + c.Timeout(); d < min {
		d = min
	}
	return d
}

// Timeout is the per-request boiler timeout as a duration.
func (c Config) Timeout() time.Duration { return time.Duration(c.Device.TimeoutSeconds) * time.Second }

// Retention is RetentionDays as a duration.
func (c Config) Retention() time.Duration { return time.Duration(c.RetentionDays) * 24 * time.Hour }

// DBPath is the SQLite file inside the data directory.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "guntacontrol.db") }

// IsReadOnly reports whether writes to the boiler are currently disabled.
func (c Config) IsReadOnly() bool { return c.ReadOnly == nil || *c.ReadOnly }

func (c Config) Validate() error {
	if c.Device.Host == "" {
		return errors.New("device.host must be set")
	}
	for name, v := range map[string]float64{
		"heatKWh": c.Counters.HeatKWh, "pelletsKg": c.Counters.PelletsKg,
		"starts": float64(c.Counters.Starts), "runtimeHours": c.Counters.RuntimeHours,
	} {
		if v < 0 {
			return fmt.Errorf("counters.%s must not be negative (start value of the running counter)", name)
		}
	}
	return nil
}

// Store holds the current configuration and persists changes back to the YAML file.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// Load reads path; a missing file yields the defaults (and the file is created on the
// first Save). Environment variables GUNTAMATIC_KEY / GUNTAMATIC_WRITE_KEY fill the
// device keys when the file leaves them empty, so an existing .env keeps working.
func Load(path string) (*Store, error) {
	s := &Store{path: path}
	// Defaults a bool cannot tell apart from an explicit false: set before reading.
	s.cfg.Loxone.HideUnconnected = true
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := yaml.Unmarshal(b, &s.cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if s.cfg.Device.Key == "" {
		s.cfg.Device.Key = os.Getenv("GUNTAMATIC_KEY")
	}
	if s.cfg.Device.WriteKey == "" {
		s.cfg.Device.WriteKey = os.Getenv("GUNTAMATIC_WRITE_KEY")
	}
	s.cfg.applyDefaults()
	return s, s.cfg.Validate()
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Update applies fn to a copy, validates and saves it back to the YAML file.
func (s *Store) Update(fn func(*Config)) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cfg
	fn(&c)
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return s.cfg, err
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return s.cfg, err
	}
	if dir := filepath.Dir(s.path); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return s.cfg, err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return s.cfg, err
	}
	s.cfg = c
	return c, nil
}

// --- SettingsStore for the API ------------------------------------------------

// AllowWrite reports the master write capability.
func (s *Store) AllowWrite() bool { return s.Get().AllowWrite }

// ReadOnly reports the current write-protection state.
func (s *Store) ReadOnly() bool { return s.Get().IsReadOnly() }

// SetReadOnly persists the write-protection toggle to the YAML file.
func (s *Store) SetReadOnly(on bool) error {
	_, err := s.Update(func(c *Config) { c.ReadOnly = &on })
	return err
}

// LoxoneHide returns the channels hidden from Loxone and whether placeholder
// readings of unconnected sensors are hidden too.
func (s *Store) LoxoneHide() ([]string, bool) {
	l := s.Get().Loxone
	return l.Hide, l.HideUnconnected
}

// LoxoneLegacyKeys reports whether renamed Loxone keys are also sent under their old name.
func (s *Store) LoxoneLegacyKeys() bool { return s.Get().Loxone.LegacyKeys }

// OverviewCircuits returns the heating circuits shown on the dashboard.
func (s *Store) OverviewCircuits() []int { return s.Get().Overview.Circuits }

// OverviewHideCircuits returns the circuits left out of the dashboard; none when
// overview.circuits selects the circuits explicitly.
func (s *Store) OverviewHideCircuits() []int {
	o := s.Get().Overview
	if len(o.Circuits) > 0 {
		return []int{}
	}
	return o.HideCircuits
}

// LoxoneMaxAge returns the data age after which Loxone reports online=0.
func (s *Store) LoxoneMaxAge() time.Duration { return s.Get().LoxoneMaxAge() }
