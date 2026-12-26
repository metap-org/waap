package onboarding_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/metap-org/metap/pkg/auth/identity"
	"github.com/metap-org/waap/m-management/zones/onboarding"
	"github.com/stretchr/testify/assert"
)

// db answers every single-row query with err.
type db struct{ err error }

var _ identity.DBTX = db{}

func (d db) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, d.err
}

func (d db) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, d.err }

func (d db) QueryRow(context.Context, string, ...any) pgx.Row { return row(d) }

type row db

func (r row) Scan(...any) error { return r.err }

func emailsOver(d identity.DBTX, err error) onboarding.MemberEmails {
	return onboarding.MemberEmails{
		DB:     func(context.Context) (identity.DBTX, error) { return d, err },
		Tenant: uuid.New(),
	}
}

func TestAMemberWhoIsGoneHasNoAddress(t *testing.T) {
	got, err := emailsOver(db{err: pgx.ErrNoRows}, nil).EmailOf(t.Context(), uuid.New())
	assert.NoError(t, err)
	assert.Empty(t, got)

	_, err = emailsOver(db{err: errDown}, nil).EmailOf(t.Context(), uuid.New())
	assert.ErrorIs(t, err, errDown)
	_, err = emailsOver(nil, errDown).EmailOf(t.Context(), uuid.New())
	assert.ErrorIs(t, err, errDown)
}
