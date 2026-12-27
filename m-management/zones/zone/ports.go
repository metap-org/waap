// Layer: APP · ports. What the zone service needs from other modules. Each is implemented where the
// knowledge lives; a unit test of this package puts a generated mock there (`go generate`).

package zone

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
)

// Guards is what a zone write is checked against (guard.ZoneChecks).
type Guards interface {
	WithinQuota(
		ctx context.Context,
		data action.Object,
		who *permission.RequestContext,
		write func(context.Context) error,
	) error
	CheckChange(
		ctx context.Context,
		id uuid.UUID,
		data action.Object,
		who *permission.RequestContext,
	) error
}

// Groups judges what puts a zone in a zone group (guard.Groups).
type Groups interface {
	MayManage(ctx context.Context, account uuid.UUID, rc *permission.RequestContext) (bool, error)
	AccountOf(
		ctx context.Context,
		group uuid.UUID,
		rc *permission.RequestContext,
	) (uuid.UUID, error)
	ForNewZone(
		ctx context.Context,
		group uuid.UUID,
		rc *permission.RequestContext,
	) (uuid.UUID, error)
	WithRoom(
		ctx context.Context,
		group uuid.UUID,
		rc *permission.RequestContext,
		write func(context.Context) error,
	) error
}

// RoleRevoker takes away the roles held on a zone (zonegroup.Roles).
type RoleRevoker interface {
	RevokeOn(
		ctx context.Context,
		rc *permission.RequestContext,
		scopeType string,
		id uuid.UUID,
	) error
}

// Network looks outside: DNS and origins (netcheck.Config).
type Network interface {
	CheckRouting(hostname string) (routed bool, checked map[string]any)
	ProbeOrigin(ctx context.Context, spec netcheck.OriginSpec) map[string]any
	ResolveHostname(ctx context.Context, typed string) (netcheck.HostnameView, error)
	LockGuide() netcheck.LockGuide
}

// Reports reads a zone's policy (policy.Reports).
type Reports interface {
	Validate(
		ctx context.Context,
		zoneID uuid.UUID,
		who *permission.RequestContext,
	) (policy.ValidationReport, error)
	SyncConfigState(
		ctx context.Context,
		zoneID uuid.UUID,
		who *permission.RequestContext,
	) (map[string]any, error)
	Common(ctx context.Context, who *permission.RequestContext) (policy.CommonRules, error)
	Export(ctx context.Context, who *permission.RequestContext) (policy.ExportDocument, error)
	Usage(
		ctx context.Context,
		who *permission.RequestContext,
		in policy.UsageIn,
	) (policy.UsageView, error)
}

// Presets gives a zone a starting set of protections (presets.Applier).
type Presets interface {
	Apply(
		ctx context.Context,
		zoneID uuid.UUID,
		key string,
		who *permission.RequestContext,
	) (presets.Result, error)
}

// API is what the routes call: *Service.
type API interface {
	VerifyDNS(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (netcheck.ZoneDNSCheck, error)
	TestOrigin(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (map[string]any, error)
	ValidatePolicy(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (policy.ValidationReport, error)
	SyncConfigState(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (map[string]any, error)
	ApplyPreset(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in PresetInput,
	) (presets.Result, error)
	EnableUnderAttack(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in UnderAttackInput,
	) (UnderAttackView, error)
	DisableUnderAttack(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (UnderAttackView, error)
	NewOriginKey(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (OriginKeyView, error)
	CheckOriginLock(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (OriginLockView, error)
	SkipOriginLock(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in SkipOriginLockInput,
	) (OriginLockView, error)
	Remove(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (RemovedView, error)
	Restore(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (RemovedView, error)
	CommonRules(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (policy.CommonRules, error)
	SetZoneGroup(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
		in ZoneGroupInput,
	) (ZoneGroupView, error)
	OfferTransfer(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (TransferOffer, error)
	CancelTransfer(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (TransferOffer, error)
	AcceptTransfer(
		ctx context.Context,
		who *permission.RequestContext,
		in AcceptTransferInput,
	) (TransferResult, error)
	OriginLockGuide(
		ctx context.Context,
		who *permission.RequestContext,
	) (netcheck.LockGuide, error)
	ExportData(ctx context.Context, who *permission.RequestContext) (policy.ExportDocument, error)
	ResolveHostname(
		ctx context.Context,
		who *permission.RequestContext,
		in HostnameInput,
	) (netcheck.HostnameView, error)
	ProbeOrigin(
		ctx context.Context,
		who *permission.RequestContext,
		in ProbeOriginInput,
	) (map[string]any, error)
	PlanUsage(
		ctx context.Context,
		who *permission.RequestContext,
		in policy.UsageIn,
	) (policy.UsageView, error)
}
