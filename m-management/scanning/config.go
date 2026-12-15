// Layer: APP · config. Reads the environment once, in cmd/.

package scanning

import (
	"time"

	"github.com/metap-org/metap/pkg/kit/env"
	"github.com/metap-org/metap/pkg/web"
)

// Config is what the scanning domain reads from its environment, once, in cmd/.
type Config struct {
	// ScannerURL is where a scan request is handed off. Empty (the default) means "no scanner
	// deployed": the job still queues, which is the honest state: something asked for a scan and
	// nothing is going to run it yet.
	ScannerURL string
	// ScannerToken is the secret shared with c-scanner, sent as a bearer token with every job. A
	// scanner URL without it refuses every hand-off rather than send an unsigned one.
	ScannerToken string
}

// LoadConfig reads the settings: the environment, then the config file (CONFIG_FILE), then the default.
func LoadConfig() Config {
	return Config{
		ScannerURL:   env.String("SCANNER_URL", ""),
		ScannerToken: env.String("SCANNER_TOKEN", ""),
	}
}

// Scanner is the configured scanner backend, nil when there is none.
func (c Config) Scanner() Scanner {
	if c.ScannerURL == "" {
		return nil
	}
	return httpScanner{
		url:   c.ScannerURL,
		token: c.ScannerToken,
	}
}

// scannerTimeout bounds the hand-off request to the scanner backend (the scan itself runs on).
const scannerTimeout = 15 * time.Second

// Service is the scanning service as the process runs it.
func (c Config) Service(state *web.State) Service {
	return Service{
		Records: state.BaseRecords(),
		Sink:    state.Sink(),
		Scanner: c.Scanner(),
	}
}
