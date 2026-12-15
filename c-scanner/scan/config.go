package scan

import (
	"fmt"
	"time"

	"github.com/metap-org/metap/pkg/kit/env"
	"github.com/metap-org/metap/pkg/kit/httpx"
)

// Config is what waf-scanner reads from its environment, once, at boot.
type Config struct {
	Host string
	Port int
	// Token is the secret shared with management (SCANNER_TOKEN on both sides): a job without it
	// is refused.
	Token string
	// ManagementURL and APIKey: where results go, and as whom (a service account's "mk_" key).
	ManagementURL string
	APIKey        string
	// Engine names the scan engine: "fixed" reports no findings (development).
	Engine string
	// Workers, QueueSize and Limits bound the load: Workers jobs at once (D5: 10), QueueSize more
	// waiting, each stopped at its time limit (D5: 15 minutes quickScan, 60 otherwise).
	Workers   int
	QueueSize int
	Limits    Limits
}

// Load reads the configuration. A missing secret or an unknown engine stops the boot.
func Load() (Config, error) {
	token, err := env.Require("SCANNER_TOKEN")
	if err != nil {
		return Config{}, err
	}
	apiKey, err := env.Require("SCANNER_API_KEY")
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		Host:          env.String("HOST", "0.0.0.0"),
		Port:          env.Int("PORT", 4200),
		Token:         token,
		ManagementURL: env.String("MANAGEMENT_URL", "http://localhost:3000"),
		APIKey:        apiKey,
		Engine:        env.String("SCANNER_ENGINE", ""),
		Workers:       env.Int("SCAN_WORKERS", 10),
		QueueSize:     env.Int("SCAN_QUEUE_SIZE", 100),
		Limits: Limits{
			Quick: env.Seconds("QUICK_SCAN_TIMEOUT_SECONDS", 15*time.Minute),
			Full:  env.Seconds("SCAN_TIMEOUT_SECONDS", time.Hour),
		},
	}
	if _, err := cfg.engine(); err != nil {
		return Config{}, err
	}
	if cfg.Workers < 1 || cfg.QueueSize < 1 {
		return Config{}, fmt.Errorf("SCAN_WORKERS and SCAN_QUEUE_SIZE must be at least 1")
	}
	return cfg, nil
}

// Addr is the listen address.
func (c Config) Addr() string { return fmt.Sprintf("%s:%d", c.Host, c.Port) }

func (c Config) engine() (Engine, error) {
	switch c.Engine {
	case "fixed":
		return Fixed{}, nil
	default:
		return nil, fmt.Errorf("SCANNER_ENGINE %q is not one of: fixed", c.Engine)
	}
}

// Runner is the runner the configuration describes.
func (c Config) Runner() Runner {
	engine, _ := c.engine() // checked by Load
	return Runner{
		Engine: engine,
		Reporter: Callback{
			Base:     c.ManagementURL,
			APIKey:   c.APIKey,
			Client:   httpx.NewClient(30 * time.Second),
			Attempts: 4,
			Backoff:  2 * time.Second,
		},
		Limits: c.Limits,
	}
}
