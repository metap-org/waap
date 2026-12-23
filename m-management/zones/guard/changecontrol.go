// Layer: APP · guard. Makes an account's change control hold, and keeps change requests out of reach of clients.

package guard

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// ---- change control ----------------------------------------------------------------------------

type publishingKey struct{}

// Publishing marks the context a change request applies its operations under, so they pass change
// control. Only server code can set it: nothing a client sends reaches a context key.
func Publishing(ctx context.Context) context.Context {
	return context.WithValue(ctx, publishingKey{}, true)
}

// IsPublishing says whether ctx was marked by Publishing.
func IsPublishing(ctx context.Context) bool { v, _ := ctx.Value(publishingKey{}).(bool); return v }

// ChangeControl is how a change reaches the zone: its account's setting. uuid.Nil asks about the
// global records, which reach every zone: the strictest setting of any open account. It is off
// when the zone has no account or does not exist (the write is then refused for its own reason). The zone and account are
// read as admin: the answer must not depend on what the caller may see. A removed zone takes no
// change at all (ADR-0055): asking about one is refused with RemovedZone.
func ChangeControl(
	ctx context.Context,
	backend action.Backend,
	zoneID uuid.UUID,
	rc *permission.RequestContext,
) (string, error) {
	admin := versions.AsAdmin(rc)
	if zoneID == uuid.Nil {
		return strictestControl(ctx, backend, admin)
	}
	zone, err := backend.Get(ctx, model.Zones, zoneID, admin)
	if err != nil {
		return offWhenMissing(err)
	}
	if err := RefuseRemoved(zone.Record); err != nil {
		return "", err
	}
	raw, _ := jx.AsString(zone.Record.Data[model.FieldAccountID])
	accountID, err := uuid.Parse(raw)
	if err != nil {
		return model.ChangeControlOff, nil
	}
	account, err := backend.Get(ctx, model.Accounts, accountID, admin)
	if err != nil {
		return offWhenMissing(err)
	}
	if mode, _ := jx.AsString(account.Record.Data[model.FieldChangeControl]); mode != "" {
		return mode, nil
	}
	return model.ChangeControlOff, nil
}

// RefuseRemoved refuses a change to a removed zone or to its policy (ADR-0055): it is restored first.
func RefuseRemoved(zone action.Record) error {
	if StatusOf(zone) == model.ZoneStatusRemoved {
		return action.Conflict(model.ErrZoneRemoved, "This zone is removed: restore it first.")
	}
	return nil
}

// StatusOf is a record's workflow state: its status field, else the framework column.
func StatusOf(r action.Record) string {
	if s, _ := jx.AsString(r.Data[model.FieldStatus]); s != "" {
		return s
	}
	if r.Status != nil {
		return *r.Status
	}
	return ""
}

// strictness orders the settings, so the strictest of several accounts can be taken.
var strictness = map[string]int{
	model.ChangeControlOff:      0,
	model.ChangeControlReview:   1,
	model.ChangeControlFourEyes: 2,
}

func strictestControl(
	ctx context.Context,
	backend action.Backend,
	admin *permission.RequestContext,
) (string, error) {
	strictest := model.ChangeControlOff
	for offset := int64(0); ; offset += versions.SnapshotPage {
		page, err := backend.List(ctx, model.Accounts, query.ListInput{
			Limit:  versions.SnapshotPage,
			Offset: offset,
		}, admin)
		if err != nil {
			return "", err
		}
		for _, account := range page.Data {
			// A closed account has no running zone for a global record to reach.
			if status, _ := jx.AsString(
				account.Data[model.FieldStatus],
			); status == model.AccountClosed {
				continue
			}
			if mode, _ := jx.AsString(
				account.Data[model.FieldChangeControl],
			); strictness[mode] > strictness[strictest] {
				strictest = mode
			}
		}
		if int64(len(page.Data)) < versions.SnapshotPage {
			return strictest, nil
		}
	}
}

// offWhenMissing reads "not there" as off; any other failure stops the write.
func offWhenMissing(err error) (string, error) {
	if se, ok := action.AsError(err); ok && se.Status == http.StatusNotFound {
		return model.ChangeControlOff, nil
	}
	return "", err
}

// changeControlGuard refuses (1) every client write to a change request, and (2) a direct write to the
// policy of a zone whose account has change control on, except the emergency channel: creating a
// temporary rule that only restricts, and removing a temporary one.
// Global records are under control as soon as any open account is. The zone settings that change
// what the edge does (ZoneTrafficSettings) are under control too, checked by the zone service
// (CheckTrafficSettings); pausing a zone is not, being part of the emergency channel (BR-6). Rollback is checked by its action, which does not write through here.
//
// Not covered: switching change control off, deleting a zone, and moving a zone to another account
// (all need rights only an admin has, and are audited).
type changeControlGuard struct{ action.Backend } // reads pass through

// ZoneTrafficSettings are the zone fields that change how traffic is handled.
var ZoneTrafficSettings = []string{
	model.FieldProtectionMode, model.FieldOriginAddress, model.FieldOriginProtocol,
	model.FieldOriginPort, model.FieldOriginHostHeader,
	// Which origin key the edge sends (ADR-0051): switching it can lock the edge out of the origin.
	model.FieldOriginKeySlot,
	// Where the client's address comes from (ADR-0054): every IP rule, limit and list follows it.
	model.FieldClientIPSource, model.FieldCDNProvider, model.FieldClientIPHeader,
	model.FieldTrustedRanges, model.FieldCDNOnly,
	// TLS settings (ADR-0056): whether the origin's certificate is checked, HSTS, the redirect.
	model.FieldOriginTLSMode, model.FieldHSTSMaxAge, model.FieldHSTSIncludeSubdomains,
	model.FieldHSTSPreload, model.FieldHTTPSRedirect,
}

// changedSettings lists the traffic settings data would set to something else than current has.
// Sending a value back unchanged is not a change.
func changedSettings(current, data action.Object) []string {
	var out []string
	for _, field := range ZoneTrafficSettings {
		if next, sent := data[field]; sent && !sameSetting(current[field], next) {
			out = append(out, field)
		}
	}
	return out
}

// CheckTrafficSettings refuses a direct change of a zone's traffic settings while its account has
// change control on. A change request being published passes (Publishing).
func CheckTrafficSettings(
	ctx context.Context,
	records action.Backend,
	id uuid.UUID,
	data action.Object,
	rc *permission.RequestContext,
) error {
	if IsPublishing(ctx) ||
		!slices.ContainsFunc(
			ZoneTrafficSettings,
			func(f string) bool { _, ok := data[f]; return ok },
		) {
		return nil
	}
	got, err := records.Get(ctx, model.Zones, id, rc)
	if err != nil {
		return err
	}
	changed := changedSettings(got.Record.Data, data)
	if len(changed) == 0 {
		return nil
	}
	mode, err := ChangeControl(ctx, records, id, rc)
	if err != nil || mode == model.ChangeControlOff {
		return err
	}
	return action.Conflict(
		model.ErrChangeRequestRequired,
		"This zone's account requires a change request to change "+strings.Join(
			changed,
			", ",
		)+". Pausing the zone does not need one.",
	)
}

func (g *changeControlGuard) Create(
	ctx context.Context,
	entity string,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if entity == model.ChangeRequests {
		return action.Record{}, errChangeRequestReadOnly()
	}
	return g.Backend.Create(ctx, entity, data, rc, reason)
}

func (g *changeControlGuard) Update(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	expectedVersion int32,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if entity == model.ChangeRequests {
		return action.Record{}, errChangeRequestReadOnly()
	}
	return g.Backend.Update(ctx, entity, id, expectedVersion, data, rc, reason)
}

func (g *changeControlGuard) Transition(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	move action.Move,
	data action.Object,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	verb, expectedVersion := move.Action, move.ExpectedVersion
	if entity == model.ChangeRequests {
		return action.Record{}, errChangeRequestReadOnly()
	}
	return g.Backend.Transition(ctx, entity, id, action.Move{
		Action:          verb,
		ExpectedVersion: expectedVersion,
	}, data, rc, reason)
}

func (g *changeControlGuard) Delete(
	ctx context.Context,
	entity string,
	id uuid.UUID,
	expectedVersion int32,
	rc *permission.RequestContext,
	reason *string,
) (action.Record, error) {
	if entity == model.ChangeRequests {
		return action.Record{}, errChangeRequestReadOnly()
	}
	return g.Backend.Delete(ctx, entity, id, expectedVersion, rc, reason)
}

func errChangeRequestReadOnly() error {
	return action.Forbidden("A change request is written only by its actions.")
}

// sameSetting compares two values of a traffic setting whatever their spelling (spaces, key order),
// lists too (a zone's CDN ranges): a form that sends a setting back unchanged changes nothing. An
// absent value equals null.
func sameSetting(a, b json.RawMessage) bool {
	var x, y any
	if a != nil && json.Unmarshal(a, &x) != nil {
		return false
	}
	if b != nil && json.Unmarshal(b, &y) != nil {
		return false
	}
	cx, _ := json.Marshal(x) // decoded JSON: cannot fail
	cy, _ := json.Marshal(y)
	return string(cx) == string(cy)
}
