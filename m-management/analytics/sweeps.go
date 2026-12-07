package analytics

import (
	"context"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
)

// Sweeps reads recent events for the system's own passes over them (incident correlation, alert
// evaluation), whose routes have already decided who may run them: every zone, signed per read.
type Sweeps struct {
	Client *Client
	Tokens *ReadTokens
	// Limit bounds one read.
	Limit int
}

// Recent is the events since since, newest first. An Analytics error keeps its own status (401
// stays 401, 503 stays 503) instead of turning into a generic 500.
func (s Sweeps) Recent(
	ctx context.Context,
	rc *permission.RequestContext,
	filters map[string]string,
	since time.Time,
) ([]action.Record, error) {
	token, err := s.Tokens.AllZones(rc)
	if err != nil {
		return nil, err
	}
	events, err := s.Client.Window(ctx, token, filters, since, s.Limit)
	if err != nil {
		return nil, failure(err)
	}
	return events, nil
}
