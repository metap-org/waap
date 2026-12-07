// Layer: APP · service.

// Package rollback serves policy versions (waf.policy_versions) and restores a zone to one of them. Restoring a zone's policy to an earlier version (action rollback on waf.policy_versions).

package rollback

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// Service restores policy versions. It reads and writes through the record service directly, not the
// guards: a restore records its own single version.
type Service struct {
	Records action.Backend
	Sink    action.Sink
}

// Rollback makes the zone's rules, DDoS policies and IP lists equal to a version's snapshot. The
// whole restore is one step, so a failure part-way leaves the zone as it was instead of half
// restored, and the rollback's own version is recorded with it.
func (s Service) Rollback(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (versions.RollbackResult, error) {
	// 1. Under change control a rollback needs no approval only because its target was approved before.
	// (RollbackToVersion reads the version as the caller itself, so a version they may not read fails there.)
	if err := s.requireApprovedTarget(ctx, id, who); err != nil {
		return versions.RollbackResult{}, err
	}
	// 2. Restore it, all or nothing.
	unit, err := action.NewUnit(s.Sink, who)
	if err != nil {
		return versions.RollbackResult{}, err
	}
	var result versions.RollbackResult
	err = unit.Step(ctx, "rollback", func(ctx context.Context) error {
		var err error
		result, err = versions.RollbackToVersion(ctx, s.Records, id, who)
		return err
	})
	if err != nil {
		return versions.RollbackResult{}, err
	}
	return result, unit.Close(ctx)
}

// requireApprovedTarget: under change control a rollback needs no approval only because its target
// was approved before (BR-40).
func (s Service) requireApprovedTarget(
	ctx context.Context,
	id uuid.UUID,
	who *permission.RequestContext,
) error {
	target, err := s.Records.Get(ctx, model.PolicyVersions, id, who)
	if err != nil {
		return err
	}
	zoneID := versions.ZoneOfRule(target.Record.Data)
	mode, err := guard.ChangeControl(ctx, s.Records, zoneID, who)
	if err != nil || mode == model.ChangeControlOff {
		return err
	}
	approved, err := versions.WasApproved(ctx, s.Records, zoneID, target.Record, who)
	if err != nil || approved {
		return err
	}
	return action.Conflict(
		model.ErrRollbackNotApproved,
		"This zone's account requires approval, and this version never had it. Propose the change you want as a change request.",
	)
}
