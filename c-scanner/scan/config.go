package scan

import (
	"fmt"
	"net"
	"os"
	"os/exec"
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
	// Engine names the scan engine: "nuclei" (the default), or "fixed", which reports no findings
	// (development).
	Engine string
	// Nuclei: the executable, the pinned templates and the request rate (D5: 50 per second).
	NucleiBinary    string
	NucleiTemplates string
	RateLimit       int
	// PassKey signs the scanner's pass through the edge (SCANNER_BYPASS_KEY, the edge's
	// SCANNER_BYPASS_KEYS). Empty: scans meet the zone's WAF like any visitor.
	PassKey string
	// AllowPrivateTargets lets a scan reach a non-public address: development only.
	AllowPrivateTargets bool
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
		Engine:        env.String("SCANNER_ENGINE", "nuclei"),
		NucleiBinary:  env.String("NUCLEI_BINARY", "nuclei"),
		NucleiTemplates: env.String(
			"NUCLEI_TEMPLATES",
			"/opt/nuclei-templates",
		),
		RateLimit:           env.Int("SCAN_RATE_LIMIT", 50),
		PassKey:             env.String("SCANNER_BYPASS_KEY", ""),
		AllowPrivateTargets: env.Bool("SCANNER_ALLOW_PRIVATE_TARGETS"),
		Workers:             env.Int("SCAN_WORKERS", 10),
		QueueSize:           env.Int("SCAN_QUEUE_SIZE", 100),
		Limits: Limits{
			Quick: env.Seconds("QUICK_SCAN_TIMEOUT_SECONDS", 15*time.Minute),
			Full:  env.Seconds("SCAN_TIMEOUT_SECONDS", time.Hour),
		},
	}
	if _, err := cfg.engine(); err != nil {
		return Config{}, err
	}
	if cfg.Workers < 1 || cfg.QueueSize < 1 || cfg.RateLimit < 1 {
		return Config{}, fmt.Errorf(
			"SCAN_WORKERS, SCAN_QUEUE_SIZE and SCAN_RATE_LIMIT must be at least 1",
		)
	}
	return cfg, nil
}

// Addr is the listen address.
func (c Config) Addr() string { return fmt.Sprintf("%s:%d", c.Host, c.Port) }

func (c Config) engine() (Engine, error) {
	switch c.Engine {
	case "fixed":
		return Fixed{}, nil
	case "nuclei":
		binary, err := exec.LookPath(c.NucleiBinary)
		if err != nil {
			return nil, fmt.Errorf("NUCLEI_BINARY: %w", err)
		}
		if info, err := os.Stat(c.NucleiTemplates); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("NUCLEI_TEMPLATES %q is not a directory", c.NucleiTemplates)
		}
		return Nuclei{
			Binary:       binary,
			Templates:    c.NucleiTemplates,
			RateLimit:    c.RateLimit,
			PassKey:      c.PassKey,
			Resolver:     net.DefaultResolver,
			AllowPrivate: c.AllowPrivateTargets,
		}, nil
	default:
		return nil, fmt.Errorf("SCANNER_ENGINE %q is not one of: nuclei, fixed", c.Engine)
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
