// Layer: APP · shared checks. When a zone or a rule started holding back (ADR-0053), kept by the server.

package guard

import (
	"encoding/json"
	"time"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// A since field and the mode it dates: a zone's monitorSince dates protectionMode=monitor, a rule's
// logOnlySince dates mode=logOnly.
type sinceField struct{ mode, holding, since string }

var (
	zoneSince = sinceField{
		model.FieldProtectionMode,
		model.ProtectionMonitor,
		model.FieldMonitorSince,
	}
	ruleSince = sinceField{model.FieldRuleMode, model.RuleModeLogOnly, model.FieldLogOnlySince}
)

// StampMonitorSince returns the zone data to write with monitorSince the server's: whatever the
// client sent for it is dropped, it is set to now when the zone goes to monitor and cleared when it
// leaves it. before is the stored zone, nil for a new one.
func StampMonitorSince(before, data action.Object, now time.Time) action.Object {
	return zoneSince.stamp(before, data, now)
}

// StampLogOnlySince is StampMonitorSince for a firewall rule's logOnlySince.
func StampLogOnlySince(before, data action.Object, now time.Time) action.Object {
	return ruleSince.stamp(before, data, now)
}

// NamesMode reports whether data sets a zone's protection mode or a rule's mode: only then is the
// stored record needed to stamp it.
func NamesMode(entity string, data action.Object) bool {
	f := ruleSince
	if entity == model.Zones {
		f = zoneSince
	}
	_, ok := data[f.mode]
	return ok
}

func (f sinceField) stamp(before, data action.Object, now time.Time) action.Object {
	out := jx.Clone(data)
	delete(out, f.since)
	next, sent := data[f.mode]
	if !sent {
		return out
	}
	was := before != nil && isString(before[f.mode], f.holding)
	switch is := isString(next, f.holding); {
	case is && !was:
		out[f.since] = jx.String(now.UTC().Format(standard.TimestampMillis))
	case !is && was:
		out[f.since] = json.RawMessage("null")
	}
	return out
}
