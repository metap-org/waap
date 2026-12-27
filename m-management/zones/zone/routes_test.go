package zone_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/zonemock"
	"github.com/metap-org/waap/m-management/zones/zone"

	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/metap/pkg/web/webtest"
	"github.com/metap-org/waap/m-management/zones/entities"
	"github.com/metap-org/waap/m-management/zones/guard"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

// newRoutes is the API over a mocked service.
func newRoutes(t *testing.T) (*webtest.App, *zonemock.API) {
	app, api := webtest.New(t, entities.ZoneEntity()), zonemock.NewAPI(t)
	app.Mount(func(r *web.Router, state *web.State) { zone.Mount(r, state, api) })
	return app, api
}

func TestEveryRouteRefusesStrangers(t *testing.T) {
	app, _ := newRoutes(t)
	app.AssertProtected()
}

func TestEveryActionCallsItsMethod(t *testing.T) {
	app, api := newRoutes(t)
	id := uuid.New()
	one, all := "/api/waf.zones/"+id.String()+"/actions/", "/api/waf.zones/actions/"
	post := func(path string, body any) { app.As("admin").Post(path, body).Want(200) }

	api.EXPECT().VerifyDNS(any1, any1, id).Return(netcheck.ZoneDNSCheck{}, nil)
	post(one+"verifyDns", nil)
	api.EXPECT().TestOrigin(any1, any1, id).Return(nil, nil)
	post(one+"testOrigin", nil)
	api.EXPECT().ValidatePolicy(any1, any1, id).Return(policy.ValidationReport{}, nil)
	post(one+"validatePolicy", nil)
	api.EXPECT().SyncConfigState(any1, any1, id).Return(nil, nil)
	post(one+"syncConfigState", nil)
	api.EXPECT().
		ApplyPreset(any1, any1, id, zone.PresetInput{Preset: "api"}).
		Return(presets.Result{}, nil)
	post(one+"applyPreset", webtest.Input("preset", "api"))
	api.EXPECT().
		EnableUnderAttack(any1, any1, id, zone.UnderAttackInput{Hours: 3}).
		Return(zone.UnderAttackView{}, nil)
	post(one+"enableUnderAttack", webtest.Input("hours", 3))
	api.EXPECT().DisableUnderAttack(any1, any1, id).Return(zone.UnderAttackView{}, nil)
	post(one+"disableUnderAttack", nil)
	api.EXPECT().NewOriginKey(any1, any1, id).Return(zone.OriginKeyView{}, nil)
	post(one+"newOriginKey", nil)
	api.EXPECT().CheckOriginLock(any1, any1, id).Return(zone.OriginLockView{}, nil)
	post(one+"checkOriginLock", nil)
	api.EXPECT().
		SkipOriginLock(any1, any1, id, zone.SkipOriginLockInput{Note: "shared host"}).
		Return(zone.OriginLockView{}, nil)
	post(one+"skipOriginLock", webtest.Input("note", "shared host"))
	api.EXPECT().Remove(any1, any1, id).Return(zone.RemovedView{}, nil)
	post(one+"remove", nil)
	api.EXPECT().Restore(any1, any1, id).Return(zone.RemovedView{}, nil)
	post(one+"restore", nil)
	api.EXPECT().CommonRules(any1, any1, id).Return(policy.CommonRules{}, nil)
	post(one+"commonRules", nil)
	api.EXPECT().SetZoneGroup(any1, any1, id, zone.ZoneGroupInput{ZoneGroupID: "g"}).
		Return(zone.ZoneGroupView{}, nil)
	post(one+"setZoneGroup", webtest.Input("zoneGroupId", "g"))
	api.EXPECT().OfferTransfer(any1, any1, id).Return(zone.TransferOffer{}, nil)
	post(one+"offerTransfer", nil)
	api.EXPECT().CancelTransfer(any1, any1, id).Return(zone.TransferOffer{}, nil)
	post(one+"cancelTransfer", nil)
	api.EXPECT().
		AcceptTransfer(any1, any1, zone.AcceptTransferInput{Code: "zt_x"}).
		Return(zone.TransferResult{}, nil)
	post(all+"acceptTransfer", webtest.Input("code", "zt_x"))
	api.EXPECT().OriginLockGuide(any1, any1).Return(netcheck.LockGuide{}, nil)
	post(all+"originLockGuide", nil)
	api.EXPECT().ExportData(any1, any1).Return(policy.ExportDocument{}, nil)
	post(all+"exportData", nil)
	api.EXPECT().
		ResolveHostname(any1, any1, zone.HostnameInput{Hostname: "a.test"}).
		Return(netcheck.HostnameView{}, nil)
	post(all+"resolveHostname", webtest.Input("hostname", "a.test"))
	api.EXPECT().ProbeOrigin(any1, any1, zone.ProbeOriginInput{OriginAddress: "a"}).Return(nil, nil)
	post(all+"probeOrigin", webtest.Input("originAddress", "a"))
	api.EXPECT().PlanUsage(any1, any1, policy.UsageIn{}).Return(policy.UsageView{}, nil)
	post(all+"planUsage", nil)
}

// Routes, as main calls it, serves every declared action of the entity.
func TestEveryDeclaredActionIsRouted(t *testing.T) {
	app := webtest.New(t, entities.ZoneEntity())
	app.Mount(zone.Routes(netcheck.Config{}, nil,
		func(*web.State) model.PlanLookup { return nil },
		func(*web.State) *guard.Backend { return nil }))
	elsewhere := map[string]bool{
		model.ActionCreateChange:      true, // package changes
		model.ActionReadiness:         true, // package enforcement
		model.ActionEnableEnforcement: true,
		model.ActionCDNPresets:        true, // package cdn
		model.ActionClientIPCheck:     true,
	}
	for _, a := range entities.ZoneEntity().Actions {
		if !elsewhere[a.Name] {
			assert.True(t, app.State.ActionRouted(model.Zones, a.Name), a.Name)
		}
	}
}
