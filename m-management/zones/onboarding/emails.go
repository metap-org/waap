// Layer: APP · adapter. A member's email address, from metap's identity tables.

package onboarding

import (
	"context"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/auth/identity"
)

// MemberEmails reads a member of Tenant from the identity database DB opens.
type MemberEmails struct {
	DB     func(ctx context.Context) (identity.DBTX, error)
	Tenant uuid.UUID
}

var _ Emails = MemberEmails{}

func (m MemberEmails) EmailOf(ctx context.Context, member uuid.UUID) (string, error) {
	db, err := m.DB(ctx)
	if err != nil {
		return "", err
	}
	user, err := identity.FindUserByID(ctx, db, m.Tenant, member)
	if err != nil || user == nil {
		return "", err
	}
	return user.Email, nil
}
