package entities

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/metap-org/metap/pkg/metadata"

	"github.com/metap-org/waap/model"
)

// Who may run each zone action is a decision: this pins it, so a change shows up in review.
func TestWhoMayRunTheZoneActions(t *testing.T) {
	var got []string
	for _, def := range []struct {
		name    string
		actions []string
	}{
		{model.Zones, describe(ZoneEntity().Actions)},
		{model.Domains, describe(DomainEntity().Actions)},
		{model.ConfigVersions, describe(ConfigVersionEntity().Actions)},
		{model.ChangeRequests, describe(ChangeRequestEntity().Actions)},
	} {
		for _, a := range def.actions {
			got = append(got, def.name+" "+a)
		}
	}
	sort.Strings(got)
	// enable/disableUnderAttack change the zone and still say "read": who may run them is the right to
	// change the zone's firewall rules, which Requires cannot say. The handler checks it
	// (zones/underattack.go; TestUnderAttackModeFollowsTheRightToChangeTheZonesRules). acceptTransfer
	// says "create" on zones and its handler checks that right in the account the zone goes into
	// (zones/transfer.go, ADR-0058).
	want := `waf.change_requests approve read
waf.change_requests cancel read
waf.change_requests createGlobalChangeRequest read
waf.change_requests reject read
waf.change_requests revise read
waf.change_requests submit read
waf.config_versions rollback read
waf.domains verifyDns update
waf.zones acceptTransfer create
waf.zones applyPreset read
waf.zones cancelTransfer delete
waf.zones cdnPresets read
waf.zones checkOriginLock update
waf.zones clientIpCheck read
waf.zones commonRules read
waf.zones createChangeRequest read
waf.zones disableUnderAttack read
waf.zones enableEnforcement update
waf.zones enableUnderAttack read
waf.zones enforcementReadiness read
waf.zones exportData read
waf.zones newOriginKey update
waf.zones offerTransfer delete
waf.zones originLockGuide read
waf.zones planUsage read
waf.zones probeOrigin create
waf.zones remove delete
waf.zones resolveHostname create
waf.zones restore update
waf.zones setZoneGroup read
waf.zones skipOriginLock update
waf.zones syncConfigState read
waf.zones testOrigin update
waf.zones validatePolicy read
waf.zones verifyDns update`
	assert.Equal(
		t,
		strings.Split(want, "\n"),
		got,
		"an action that reaches the network or changes the zone by itself needs more than read",
	)
}

func describe(actions []metadata.EntityAction) []string {
	var out []string
	for _, a := range actions {
		who := a.Requires
		if len(a.Roles) > 0 {
			who = "roles=" + strings.Join(a.Roles, ",")
		}
		out = append(out, a.Name+" "+who)
	}
	return out
}

// The origin lock keys never reach the audit trail (ADR-0051), nor a transfer code's hash (ADR-0058).
func TestTheOriginKeysAreRedactedFromTheAuditTrail(t *testing.T) {
	assert.ElementsMatch(t,
		[]string{model.FieldOriginKeyA, model.FieldOriginKeyB, model.FieldTransferCodeHash},
		ZoneEntity().Audit.RedactedFields)
}
