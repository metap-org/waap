package zone_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/zones/zone"

	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/m-management/zones/policy"
	"github.com/metap-org/waap/m-management/zones/presets"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerifyDNSKeepsWhatItLearned(t *testing.T) {
	for routed, want := range map[bool]string{true: model.DNSRouted, false: model.DNSNotRouted} {
		f := newFixture(t)
		f.net.EXPECT().CheckRouting("shop.example.com").Return(routed, nil)
		got, err := f.VerifyDNS(t.Context(), f.who, f.id)
		require.NoError(t, err)
		assert.Equal(t, routed, got.DNSRouted)
		assert.Equal(t, want, f.records.Written(model.Zones)["dnsRoutingStatus"])
		assert.NotEmpty(t, f.records.Written(model.Zones)["lastDnsCheckAt"])
	}
}

func TestTestOriginKeepsTheAnswer(t *testing.T) {
	f := newFixture(t)
	// The zone's hostname is the host header when none is set.
	f.net.EXPECT().ProbeOrigin(any1, netcheck.OriginSpec{
		Address:    "203.0.113.7",
		HostHeader: "shop.example.com",
	}).
		Return(map[string]any{"reachable": true})
	_, err := f.TestOrigin(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, true, f.records.Written(model.Zones)["originReachable"])

	f.records.FailWrites(model.Zones) // a failed save does not hide the answer
	got, err := f.TestOrigin(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, true, got["reachable"])
}

func TestChecksNeedSomethingToCheck(t *testing.T) {
	f := newFixture(t)
	f.store(nil)
	_, err := f.VerifyDNS(t.Context(), f.who, f.id)
	wantStatus(t, 400, err)
	_, err = f.TestOrigin(t.Context(), f.who, f.id)
	wantStatus(t, 400, err)
}

// The Add zone form's two questions go to the network as typed.
func TestFormLookups(t *testing.T) {
	f := newFixture(t)
	f.net.EXPECT().ProbeOrigin(any1, netcheck.OriginSpec{
		Address:    "a",
		Protocol:   "http",
		Port:       81,
		HostHeader: "h.test",
	}).Return(nil)
	f.net.EXPECT().ResolveHostname(any1, "h.test").Return(netcheck.HostnameView{}, nil)

	_, err := f.ProbeOrigin(t.Context(), f.who, zone.ProbeOriginInput{
		OriginAddress:  "a",
		OriginProtocol: "http",
		OriginPort:     81,
		Hostname:       "h.test",
	})
	require.NoError(t, err)
	_, err = f.ResolveHostname(t.Context(), f.who, zone.HostnameInput{Hostname: "h.test"})
	require.NoError(t, err)
}

func TestReports(t *testing.T) {
	f := newFixture(t)
	f.reports.EXPECT().Validate(any1, f.id, f.who).Return(policy.ValidationReport{}, nil)
	f.reports.EXPECT().SyncConfigState(any1, f.id, f.who).Return(nil, nil)
	f.reports.EXPECT().Export(any1, f.who).Return(policy.ExportDocument{}, nil)
	f.reports.EXPECT().Usage(any1, f.who, policy.UsageIn{}).Return(policy.UsageView{}, nil)

	_, err := f.ValidatePolicy(t.Context(), f.who, f.id)
	require.NoError(t, err)
	_, err = f.SyncConfigState(t.Context(), f.who, f.id)
	require.NoError(t, err)
	_, err = f.ExportData(t.Context(), f.who)
	require.NoError(t, err)
	_, err = f.PlanUsage(t.Context(), f.who, policy.UsageIn{})
	require.NoError(t, err)
	f.reports.EXPECT().Common(any1, f.who).Return(policy.CommonRules{FirewallRules: 2}, nil)
	common, err := f.CommonRules(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, 2, common.FirewallRules)
}

func TestNothingHappensForAZoneThatCannotBeRead(t *testing.T) {
	f := newFixture(t)
	f.records.FailReads("get", model.Zones) // the mocks expect no call
	_, err := f.VerifyDNS(t.Context(), f.who, f.id)
	wantStatus(t, 500, err)
	_, err = f.TestOrigin(t.Context(), f.who, f.id)
	wantStatus(t, 500, err)
	_, err = f.ValidatePolicy(t.Context(), f.who, f.id)
	wantStatus(t, 500, err)
	_, err = f.SyncConfigState(t.Context(), f.who, f.id)
	wantStatus(t, 500, err)
	_, err = f.CommonRules(t.Context(), f.who, f.id)
	wantStatus(t, 500, err)
}

func TestVerifyDNSReportsAFailedSave(t *testing.T) {
	f := newFixture(t)
	f.net.EXPECT().CheckRouting(any1).Return(true, nil)
	f.records.FailWrites(model.Zones)
	_, err := f.VerifyDNS(t.Context(), f.who, f.id)
	wantStatus(t, 500, err)
}

func TestApplyPreset(t *testing.T) {
	f := newFixture(t)
	apply := func() error {
		_, err := f.ApplyPreset(t.Context(), f.who, f.id, zone.PresetInput{Preset: "api"})
		return err
	}

	f.presets.EXPECT().
		Apply(any1, f.id, "api", f.who).
		Return(presets.Result{Added: []string{"a rule"}}, nil).
		Once()
	require.NoError(t, apply())
	f.presets.EXPECT().Apply(any1, f.id, "api", f.who).Return(presets.Result{}, nil).Once()
	require.NoError(t, apply()) // nothing added, nothing to audit
	assert.Len(t, f.sink.Entries, 1)

	f.presets.EXPECT().
		Apply(any1, f.id, "api", f.who).
		Return(presets.Result{}, actiontest.ErrDown).
		Once()
	wantStatus(t, 500, apply())
	f.who = nil
	wantStatus(t, 401, apply())
}
