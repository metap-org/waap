//go:build integration

package onboarding_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/auth/identity"
	"github.com/metap-org/metap/pkg/testkit"
	"github.com/metap-org/waap/m-management/zones/onboarding"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a real database: a member's address is found, an unknown member has none.
func TestAMembersAddressComesFromTheIdentityTables(t *testing.T) {
	pool := testkit.NewPostgres(t)
	tenant := uuid.MustParse(model.SingleTenantID)
	user, err := identity.CreateUser(
		t.Context(),
		pool,
		tenant,
		"owner@shop.test",
		"a long passphrase 1",
	)
	require.NoError(t, err)
	emails := onboarding.MemberEmails{
		DB:     func(context.Context) (identity.DBTX, error) { return pool, nil },
		Tenant: tenant,
	}
	got, err := emails.EmailOf(t.Context(), user.ID)
	require.NoError(t, err)
	assert.Equal(t, "owner@shop.test", got)
	got, err = emails.EmailOf(t.Context(), uuid.New())
	require.NoError(t, err)
	assert.Empty(t, got)
}
