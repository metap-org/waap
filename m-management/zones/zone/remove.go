// Layer: APP · service. Removing a zone and bringing it back (UC-33, ADR-0055).

package zone

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// RemovedView is what remove and restore answer.
type RemovedView struct {
	Status   string `json:"status"`
	Hostname string `json:"hostname"`
	// RemovedAt and RestoreUntil are set on a removed zone.
	RemovedAt    string `json:"removedAt,omitempty"`
	RestoreUntil string `json:"restoreUntil,omitempty"`
	// CancelledChanges counts the change requests removal cancelled.
	CancelledChanges int `json:"cancelledChanges,omitempty"`
	// DomainReleased: this was the apex's last zone, so the domain's proof was reset.
	DomainReleased bool `json:"domainReleased,omitempty"`
}

// removedHostname is the name a removed zone holds instead of its own: in the .invalid top-level
// domain (RFC 2606), so it never resolves and the edge never serves it, and unique per zone.
func removedHostname(id uuid.UUID) string { return id.String() + ".removed.invalid" }

// Remove is the action remove: the zone stops being protected (the control plane no longer
// publishes it), gives up its hostname at once, its pending change requests are cancelled, and, as
// the apex's last zone, its domain's proof is reset. It stays restorable for ZoneRestoreWindowDays.
func (s *Service) Remove(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (RemovedView, error) {
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return RemovedView{}, err
	}
	if err := guard.RefuseRemoved(zone); err != nil {
		return RemovedView{}, err
	}
	hostname, _ := jx.AsString(zone.Data[model.FieldHostname])
	now := time.Now().UTC()
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return RemovedView{}, err
	}
	out := RemovedView{
		Status:       model.ZoneStatusRemoved,
		Hostname:     hostname,
		RemovedAt:    now.Format(standard.TimestampMillis),
		RestoreUntil: restoreDeadline(now).Format(standard.TimestampMillis),
	}
	err = unit.Step(ctx, "remove", func(ctx context.Context) error {
		data := noTransfer() // a pending transfer offer ends with the zone
		data[model.FieldHostname] = jx.String(removedHostname(id))
		data[model.FieldRemovedHostname] = jx.String(hostname)
		data[model.FieldRemovedAt] = jx.String(out.RemovedAt)
		if _, err := s.store.move(
			ctx,
			who,
			id,
			model.ZoneRemove,
			zone.Version,
			data,
			nil,
		); err != nil {
			return err
		}
		if out.CancelledChanges, err = s.cancelPendingChanges(ctx, who, id); err != nil {
			return err
		}
		out.DomainReleased, err = s.releaseDomain(ctx, who, zone)
		return err
	})
	if err != nil {
		return RemovedView{}, err
	}
	unit.AuditEntry(model.Zones, "zone.removed", id, out)
	return out, unit.Close(ctx)
}

// Restore is the action restore: within ZoneRestoreWindowDays a removed zone takes its hostname
// back, if no other zone has taken it, and returns to pending (activated again through the usual
// gate: its domain may have been reset). It counts against the account's plan like a new zone.
func (s *Service) Restore(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (RemovedView, error) {
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return RemovedView{}, err
	}
	if guard.StatusOf(zone) != model.ZoneStatusRemoved {
		return RemovedView{}, action.Conflict(model.ErrZoneRemoved,
			"Only a removed zone can be restored.")
	}
	removedAt, _ := time.Parse(time.RFC3339, str(zone.Data, model.FieldRemovedAt))
	if time.Now().After(restoreDeadline(removedAt)) {
		return RemovedView{}, action.Conflict(model.ErrRestoreExpired, fmt.Sprintf(
			"A zone can be restored for %d days after it was removed.",
			model.ZoneRestoreWindowDays,
		))
	}
	hostname := str(zone.Data, model.FieldRemovedHostname)
	taken, err := s.store.first(ctx, who, model.Zones, model.FieldHostname, hostname)
	if err != nil {
		return RemovedView{}, err
	}
	if taken != nil {
		return RemovedView{}, action.Conflict(model.ErrHostnameTaken,
			fmt.Sprintf("Another zone serves %s now; this one cannot take it back.", hostname))
	}
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return RemovedView{}, err
	}
	err = s.guards.WithinQuota(ctx, zone.Data, who, func(ctx context.Context) error {
		return unit.Step(ctx, "restore", func(ctx context.Context) error {
			_, err := s.store.move(ctx, who, id, model.ZoneRestore, zone.Version, action.Object{
				model.FieldHostname:        jx.String(hostname),
				model.FieldRemovedHostname: json.RawMessage("null"),
				model.FieldRemovedAt:       json.RawMessage("null"),
			}, nil)
			return err
		})
	})
	if err != nil {
		return RemovedView{}, err
	}
	out := RemovedView{
		Status:   model.ZoneStatusPending,
		Hostname: hostname,
	}
	unit.AuditEntry(model.Zones, "zone.restored", id, out)
	return out, unit.Close(ctx)
}

// cancelPendingChanges cancels the zone's change requests that were not decided yet. It is what
// removal does, not what the caller asked: as the system, whoever wrote them.
func (s *Service) cancelPendingChanges(
	ctx context.Context,
	who *permission.RequestContext,
	zoneID uuid.UUID,
) (int, error) {
	system := versions.AsAdmin(who)
	res, err := s.store.records.List(ctx, model.ChangeRequests, query.ListInput{
		Limit:   model.DefaultMaxListLimit,
		Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
	}, system)
	if err != nil {
		return 0, err
	}
	cancelled := 0
	for _, cr := range res.Data {
		switch str(cr.Data, model.FieldStatus) {
		case model.ChangeDraft, model.ChangePendingReview:
		default:
			continue
		}
		if _, err := s.store.records.Update(
			ctx,
			model.ChangeRequests,
			cr.ID,
			cr.Version,
			action.Object{
				model.FieldStatus: jx.String(model.ChangeCancelled),
			},
			system,
			nil,
		); err != nil {
			return 0, err
		}
		cancelled++
	}
	return cancelled, nil
}

// releaseDomain resets the proof of the zone's domain when no zone that is not removed is left
// under it: whoever claims the apex next proves it again (ADR-0055). The zone itself is being
// removed, whatever its row says yet.
func (s *Service) releaseDomain(
	ctx context.Context,
	who *permission.RequestContext,
	zone action.Record,
) (bool, error) {
	domainID, err := uuid.Parse(str(zone.Data, model.FieldDomainID))
	if err != nil {
		return false, nil // a zone with no domain has none to release
	}
	res, err := s.store.records.List(ctx, model.Zones, query.ListInput{
		Limit:   model.DefaultMaxListLimit,
		Filters: [][2]string{{model.FieldDomainID, domainID.String()}},
	}, versions.AsAdmin(who))
	if err != nil {
		return false, err
	}
	for _, z := range res.Data {
		if z.ID != zone.ID && guard.StatusOf(z) != model.ZoneStatusRemoved {
			return false, nil
		}
	}
	domain, err := s.store.records.Get(ctx, model.Domains, domainID, versions.AsAdmin(who))
	if err != nil {
		return false, err
	}
	_, err = s.store.records.Update(
		ctx,
		model.Domains,
		domainID,
		domain.Record.Version,
		action.Object{
			model.FieldVerificationStatus: jx.String(model.VerificationUnverified),
			model.FieldVerificationToken:  jx.String(guard.NewVerificationToken()),
		},
		versions.AsAdmin(who),
		nil,
	)
	return err == nil, err
}

// liveZone reads a zone that is to be changed: a removed one is refused (ADR-0055), so is every
// action that writes to it, except restore.
func (s *Service) liveZone(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (action.Record, error) {
	zone, err := s.store.zone(ctx, who, id)
	if err != nil {
		return action.Record{}, err
	}
	return zone, guard.RefuseRemoved(zone)
}

func restoreDeadline(removedAt time.Time) time.Time {
	return removedAt.Add(time.Duration(model.ZoneRestoreWindowDays) * 24 * time.Hour)
}

func str(data action.Object, field string) string {
	s, _ := jx.AsString(data[field])
	return s
}

// zonePolicy is what a zone's protection is made of, deleted with it when it is purged.
var zonePolicy = []string{model.FirewallRules, model.DdosPolicies, model.IPAccessLists}

// PurgeRemoved deletes the zones removed longer than ZoneRestoreWindowDays ago, with their rules,
// DDoS policies and IP lists (ADR-0055). Their scans, incidents, configuration versions and audit
// trail stay. A pass takes the oldest page; the next pass takes the rest. It returns how many it
// deleted.
func (s *Service) PurgeRemoved(
	ctx context.Context,
	who *permission.RequestContext,
	now time.Time,
) (int, error) {
	oldest := model.FieldRemovedAt
	res, err := s.store.records.List(ctx, model.Zones, query.ListInput{
		Limit:   model.DefaultMaxListLimit,
		Filters: [][2]string{{model.FieldStatus, model.ZoneStatusRemoved}},
		Sort:    &oldest,
	}, who)
	if err != nil {
		return 0, err
	}
	purged := 0
	for _, zone := range res.Data {
		removedAt, err := time.Parse(time.RFC3339, str(zone.Data, model.FieldRemovedAt))
		if err == nil && now.Before(restoreDeadline(removedAt)) {
			break // sorted oldest first: the rest are restorable still
		}
		if err := s.purge(ctx, who, zone); err != nil {
			return purged, err
		}
		purged++
	}
	return purged, nil
}

// purge deletes one removed zone and its policy, in one transaction.
func (s *Service) purge(
	ctx context.Context,
	who *permission.RequestContext,
	zone action.Record,
) error {
	unit, err := action.NewUnit(s.sink, who)
	if err != nil {
		return err
	}
	deleted := 0
	err = unit.Step(ctx, "purge", func(ctx context.Context) error {
		for _, entity := range zonePolicy {
			n, err := s.deleteAll(ctx, who, entity, zone.ID)
			if err != nil {
				return err
			}
			deleted += n
		}
		if err := s.roles.RevokeOn(ctx, who, model.ScopeZone, zone.ID); err != nil {
			return err
		}
		_, err := s.store.records.Delete(ctx, model.Zones, zone.ID, zone.Version, who, nil)
		return err
	})
	if err != nil {
		return err
	}
	unit.AuditEntry(model.Zones, "zone.purged", zone.ID, map[string]any{
		"hostname":      str(zone.Data, model.FieldRemovedHostname),
		"policyDeleted": deleted,
		"removedAt":     str(zone.Data, model.FieldRemovedAt),
	})
	return unit.Close(ctx)
}

// deleteAll deletes every record of entity in the zone, a page at a time.
func (s *Service) deleteAll(
	ctx context.Context,
	who *permission.RequestContext,
	entity string,
	zoneID uuid.UUID,
) (int, error) {
	deleted := 0
	for {
		page, err := s.store.records.List(ctx, entity, query.ListInput{
			Limit:   model.DefaultMaxListLimit,
			Filters: [][2]string{{model.FieldZoneID, zoneID.String()}},
		}, who)
		if err != nil || len(page.Data) == 0 {
			return deleted, err
		}
		for _, r := range page.Data {
			if _, err := s.store.records.Delete(
				ctx,
				entity,
				r.ID,
				r.Version,
				who,
				nil,
			); err != nil {
				return deleted, err
			}
			deleted++
		}
	}
}
