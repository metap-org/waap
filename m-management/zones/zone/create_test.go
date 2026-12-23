package zone_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) create(t *testing.T, data map[string]any) error {
	_, err := f.Create(t.Context(), f.who, fields(data), nil)
	return err
}

func TestCreateMakesTheDomainAndDefaultAccountOnce(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	require.NoError(
		t,
		f.create(
			t,
			map[string]any{"hostname": "API.Example.org", "tags": []string{" a ", "A", ""}},
		),
	)

	assert.Equal(
		t,
		[]string{"create waf.accounts", "create waf.domains", "create waf.zones"},
		f.records.Log(),
	)
	domain, created := f.records.Written(model.Domains), f.records.Written(model.Zones)
	assert.Equal(t, "example.org", domain["apexDomain"])
	assert.Equal(t, "unverified", domain["verificationStatus"])
	account := created["accountId"].(string)
	assert.Equal(t, account, domain["accountId"], "the zone's account's domain")
	assert.Equal(t, account+"/example.org", domain["claimKey"])
	assert.Equal(t, "api.example.org", created["hostname"])
	assert.Equal(t, []any{"a"}, created["tags"])

	f.records.Writes = nil
	require.NoError(t, f.create(t, map[string]any{"hostname": "b.example.org"}))
	assert.Equal(t, []string{"create waf.zones"}, f.records.Log())
}

func TestCreateTakesTheDomainsVerification(t *testing.T) {
	for status, want := range map[string]any{"verified": "verified", "unverified": nil} {
		f := newFixture(t)
		f.quotaAllows()
		account := uuid.New()
		f.records.Store(model.Accounts, account, map[string]any{"status": "active"})
		f.records.Store(
			model.Domains,
			uuid.New(),
			map[string]any{
				"apexDomain":         "example.org",
				"accountId":          account.String(),
				"claimKey":           zone.ClaimKey(account.String(), "example.org"),
				"verificationStatus": status,
			},
		)
		require.NoError(t, f.create(t, map[string]any{
			"hostname":  "www.example.org",
			"accountId": account.String(),
		}))
		assert.Equal(t, want, f.records.Written(model.Zones)["verificationStatus"], status)
	}
}

// Another account's proof of the same apex counts for nothing (ADR-0057): the zone gets its own
// account's domain, unproved.
func TestAnotherAccountsVerificationIsNotInherited(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	mine, theirs := uuid.New(), uuid.New()
	f.records.Store(model.Accounts, mine, map[string]any{"status": "active"})
	f.records.Store(model.Domains, uuid.New(), map[string]any{
		"apexDomain":         "example.org",
		"accountId":          theirs.String(),
		"claimKey":           zone.ClaimKey(theirs.String(), "example.org"),
		"verificationStatus": "verified",
	})
	require.NoError(t, f.create(t, map[string]any{
		"hostname":  "shop.example.org",
		"accountId": mine.String(),
	}))
	assert.Nil(t, f.records.Written(model.Zones)["verificationStatus"])
	domain := f.records.Written(model.Domains)
	assert.Equal(t, mine.String(), domain["accountId"])
	assert.Equal(t, "unverified", domain["verificationStatus"])
}

func TestCreateInANamedAccount(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	account := uuid.New()
	f.records.Store(model.Accounts, account, map[string]any{"status": "active"})
	require.NoError(
		t,
		f.create(t, map[string]any{"hostname": "a.example.org", "accountId": account.String()}),
	)
	assert.Equal(t, []string{"create waf.domains", "create waf.zones"}, f.records.Log())
}

// A zone without a hostname goes to the record service as it is, whose validation answers.
func TestCreateWithoutAHostnameAddsNothingElse(t *testing.T) {
	f := newFixture(t)
	f.quotaAllows()
	require.NoError(t, f.create(t, map[string]any{"name": "n"}))
	assert.Equal(t, []string{"create waf.zones"}, f.records.Log())
}

func TestCreateRefusesBadInput(t *testing.T) {
	closed := uuid.New()
	for _, tc := range []struct {
		field  string
		value  any
		status int
	}{
		{"hostname", "not a host", 422},
		{"originPort", 70000, 422},
		{"tags", "not a list", 422},
		{"tags", []string{strings.Repeat("x", 33)}, 422},
		{"tags", strings.Fields("1 2 3 4 5 6 7 8 9 10 11"), 422},
		{"verificationStatus", "verified", 422}, // only the server claims ownership
		{"accountId", "x", 422},
		{"accountId", uuid.NewString(), 404},
		{"accountId", closed.String(), 409},
	} {
		f := newFixture(t)
		f.quotaAllows()
		f.records.Store(model.Accounts, closed, map[string]any{"status": model.AccountClosed})
		data := map[string]any{"hostname": "a.example.org"}
		data[tc.field] = tc.value
		wantStatus(t, tc.status, f.create(t, data))
		assert.NotContains(t, f.records.Log(), "create waf.zones", tc.field)
	}
}

func TestCreateStopsAtTheFirstFailure(t *testing.T) {
	for _, breakIt := range []func(*fixture){
		func(f *fixture) { f.records.FailReads("list", model.Domains) },
		func(f *fixture) { f.records.FailReads("list", model.Accounts) },
		func(f *fixture) { f.records.FailWrites(model.Domains) },
		func(f *fixture) { f.records.FailWrites(model.Accounts) },
		func(f *fixture) { f.records.FailWrites(model.Zones) },
	} {
		f := newFixture(t)
		f.quotaAllows()
		breakIt(f)
		wantStatus(t, 500, f.create(t, map[string]any{"hostname": "a.example.org"}))
	}
}
