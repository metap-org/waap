package analytics

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/metap-org/metap/pkg/auth/jwks"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/metap/pkg/permission"
)

// A read token is how the Analytics plane learns what one caller may see (roadmap 121). Management
// signs it for ONE read, for the Analytics API alone (its audience is not the platform's), with a
// lifetime of a minute and the grant worked out from the caller's permissions at that moment. The
// Analytics API then enforces the grant itself, from the signature: it asks management nothing, and
// an ordinary login token reads no events there at all.
//
// The strings below are the other side of a-api/auth (ReadAudience, ZoneAccess*, the "zones" claim);
// the two modules cannot share a package, and a test on each side pins them.
const (
	ReadAudience      = "waap-analytics"
	ZoneAccessAll     = "all"
	ZoneAccessLimited = "limited"
	ClaimZoneAccess   = "zoneAccess"
	ClaimZones        = "zones"

	// ReadTTL is how long a read token lives: long enough for one read, short enough that a role
	// taken away is gone from the next one.
	ReadTTL = time.Minute
)

// EventsResource is the virtual resource a role is granted on one zone to see that zone's events
// (the entity-level policy on SecurityEvents grants every zone). It is declared here so an
// administrator can grant it in the role editor like any other permission.
const EventsResource = "waf.security_events"

func init() {
	permission.DeclareResource(permission.Resource{
		Name:        EventsResource,
		Description: "Security events of a zone",
		Actions:     []permission.ResourceAction{{Name: "read", Description: "See the security events of a zone"}},
	})
}

// ReadTokens signs the token that says what one read may see.
type ReadTokens struct {
	// Signer is management's own signing key (the single issuer). Nil mints nothing.
	Signer *jwks.TokenSigner
	// Tenant is the tenant claim the token carries. Analytics holds one tenant's data, so it is the
	// deployment's constant (model.SingleTenantID); nothing in the scope names it.
	Tenant uuid.UUID
}

func forbidden(msg string) error {
	return crud.NewServiceErrorMsg(http.StatusForbidden, errcode.Forbidden, msg)
}

// ForScope returns a read token for a scope metap's virtual-entity adapter has already decided the
// caller may read through: every zone when the scope is the whole tenant, else the zones it names.
// A scope limited on anything but zone is refused, since Analytics cannot enforce it.
func (t *ReadTokens) ForScope(s scope.Scope) (string, error) {
	if t == nil || t.Signer == nil {
		return "", forbidden("Security events are not readable here.")
	}
	tenant := t.Tenant
	limits := s.Limits()
	for dim := range limits {
		if dim != "zone" {
			return "", forbidden("Security events can only be limited by zone.")
		}
	}
	if zones, limited := limits["zone"]; limited {
		return t.mint(tenant, uuid.Nil, ZoneAccessLimited, zones)
	}
	return t.mint(tenant, uuid.Nil, ZoneAccessAll, nil)
}

// AllZones returns a read token for every zone, with no permission check. It is for
// the system's own sweeps (incident correlation, alert evaluation), whose route has already decided
// who may run them; a person's read goes through ForCaller.
func (t *ReadTokens) AllZones(rc *permission.RequestContext) (string, error) {
	if t == nil {
		return "", forbidden("Security events are not readable here.")
	}
	tenant, err := uuid.Parse(rc.TenantID)
	if err != nil {
		return "", errors.New("analytics: the caller has no tenant")
	}
	user, _ := uuid.Parse(rc.UserID) // a service identity may have none
	return t.mint(tenant, user, ZoneAccessAll, nil)
}

func (t *ReadTokens) mint(tenant, user uuid.UUID, access string, zones []string) (string, error) {
	claims := map[string]any{ClaimZoneAccess: access}
	if access == ZoneAccessLimited {
		if zones == nil {
			zones = []string{}
		}
		claims[ClaimZones] = zones
	}
	return jwks.MintDownstream(t.Signer, jwks.DownstreamToken{
		Audience: ReadAudience, TenantID: tenant, UserID: user, TTL: ReadTTL, Claims: claims,
	})
}
