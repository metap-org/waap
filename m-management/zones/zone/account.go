// Layer: APP · service. Puts a new zone in its account.

package zone

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/kit/errcode"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/m-management/zones/versions"
	"github.com/metap-org/waap/model"
)

// assignAccount returns data with the account the zone goes into.
func (s *Service) assignAccount(ctx context.Context, who *permission.RequestContext, data crud.JsonObject) (crud.JsonObject, error) {
	id, err := s.accountFor(ctx, who, data)
	if err != nil {
		return nil, err
	}
	out := jx.Clone(data)
	out[model.FieldAccountID] = jx.String(id.String())
	return out, nil
}

// accountFor returns the account a new zone goes into: the one named in data (it must exist
// and be open), else the tenant's default account, created on first use.
func (s *Service) accountFor(ctx context.Context, who *permission.RequestContext, data crud.JsonObject) (uuid.UUID, error) {
	if raw, ok := jx.AsString(data[model.FieldAccountID]); ok && raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return uuid.Nil, crud.NewServiceErrorFields(422, errcode.ValidationFailed,
				map[string][]string{model.FieldAccountID: {"not a valid id"}})
		}
		got, err := s.store.records.Get(ctx, model.Accounts, id, who)
		if err != nil {
			return uuid.Nil, err
		}
		if status, _ := jx.AsString(got.Record.Data[model.FieldStatus]); status == model.AccountClosed {
			return uuid.Nil, crud.NewServiceErrorMsg(http.StatusConflict, model.ErrAccountClosed, "This account is closed and takes no new zones.")
		}
		return id, nil
	}
	existing, err := s.store.first(ctx, who, model.Accounts, model.FieldSlug, model.DefaultAccountSlug)
	if err != nil {
		return uuid.Nil, err
	}
	if existing != nil {
		return existing.ID, nil
	}
	// A tenant's first zone creates its default account, which the caller may not be allowed to
	// create by hand; it is housekeeping, not a grant.
	created, err := s.store.records.Create(ctx, model.Accounts, crud.JsonObject{
		model.FieldName: jx.String("Default"),
		model.FieldSlug: jx.String(model.DefaultAccountSlug),
	}, versions.AsAdmin(who), nil)
	if err != nil {
		return uuid.Nil, err
	}
	return created.ID, nil
}
