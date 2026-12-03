package core

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"kino-go/core/cache"
)

// Config is /etc/kino.json. Each module reads its own section from Modules. Every module built into kino is on
// unless its section says "enabled": false: a config written before a module existed still gets it (a new install's
// config once had no ratings, reactions or TV, and their screens hung on a page instead of an answer).
type Config struct {
	Listen    string                     `json:"listen"`     // default ":9118"
	PublicURL string                     `json:"public_url"` // external base URL; empty = taken from the request
	DataDir   string                     `json:"data_dir"`   // default /var/lib/kino
	LogLevel  string                     `json:"log_level"`  // debug | info | warn | error
	Cache     cache.Config               `json:"cache"`
	Modules   map[string]json.RawMessage `json:"modules"`
}

func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Listen == "" {
		c.Listen = ":9118"
	}
	if c.DataDir == "" {
		c.DataDir = "/var/lib/kino"
	}
	return c, nil
}

func (c *Config) moduleEnabled(id string) bool {
	raw, ok := c.Modules[id]
	if !ok {
		return true
	}
	var s struct {
		Enabled *bool `json:"enabled"`
	}
	json.Unmarshal(raw, &s)
	return s.Enabled == nil || *s.Enabled
}

// Duration is a time.Duration that reads "15m" / "2h" or a number of seconds from JSON.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case float64:
		*d = Duration(time.Duration(x * float64(time.Second)))
	case string:
		p, err := time.ParseDuration(x)
		if err != nil {
			return err
		}
		*d = Duration(p)
	default:
		return fmt.Errorf("duration: %s", b)
	}
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// Or returns d, or def when d is zero.
func (d Duration) Or(def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return time.Duration(d)
}
