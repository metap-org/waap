package analytics

import (
	"context"
	"errors"

	"github.com/metap-org/waap/model"

	"github.com/google/uuid"

	"encoding/json"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/auth/jwks"
	"github.com/metap-org/metap/pkg/kit/scope"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/virtual"
)

// SecurityEventRepository is waf.security_events as a metap virtual entity: Analytics (ClickHouse) holds the
// records and metap's adapter does the rest — who may read, which zones, filter and limit checks.
// Each read signs a one-minute token for the scope it is handed and sends that, never the caller's
// own token, so the Analytics API enforces the grant itself from the signature.
type SecurityEventRepository struct {
	Client *Client
	Tokens *ReadTokens
}

var _ virtual.Repository = (*SecurityEventRepository)(nil)

func (r *SecurityEventRepository) Capabilities() virtual.Capabilities {
	return virtual.Capabilities{
		Aggregate: true,
		Cursor:    true,
	}
}

func (r *SecurityEventRepository) Find(ctx context.Context, q virtual.Query) (virtual.Page, error) {
	tok, err := r.Tokens.ForScope(q.Scope)
	if err != nil {
		return virtual.Page{}, err
	}
	p := ListParams{
		Filters: map[string]string{},
		Limit:   int(q.Limit),
	}
	for _, f := range q.Filters {
		if f[1] != "" {
			p.Filters[f[0]] = f[1]
		}
	}
	// "-occurredAt" (the default) is newest first, which is the API's own order; only the
	// ascending field name changes it.
	if q.Sort != nil && *q.Sort == "occurredAt" {
		p.Ascending = true
	}
	if q.Cursor != nil {
		p.Cursor = *q.Cursor
	}
	page, err := r.Client.List(ctx, tok, p)
	if err != nil {
		return virtual.Page{}, failure(err)
	}
	out := virtual.Page{
		NextCursor: page.NextCursor,
		Records:    make([]virtual.Record, 0, len(page.Records)),
	}
	for _, e := range page.Records {
		out.Records = append(out.Records, toVirtual(e))
	}
	return out, nil
}

func (r *SecurityEventRepository) FindOne(
	ctx context.Context,
	s scope.Scope,
	id uuid.UUID,
) (virtual.Record, error) {
	tok, err := r.Tokens.ForScope(s)
	if err != nil {
		return virtual.Record{}, err
	}
	e, err := r.Client.Get(ctx, tok, id)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			return virtual.Record{}, virtual.ErrNotFound
		}
		return virtual.Record{}, failure(err)
	}
	return toVirtual(e), nil
}

func (r *SecurityEventRepository) Aggregate(
	ctx context.Context,
	q virtual.AggQuery,
) ([]json.RawMessage, error) {
	tok, err := r.Tokens.ForScope(q.Scope)
	if err != nil {
		return nil, err
	}
	req := AggregateSpec{
		Metrics:   q.Spec.Metrics,
		GroupBy:   deref(q.Spec.GroupBy),
		Bucket:    deref(q.Spec.Bucket),
		TimeField: deref(q.Spec.TimeField),
		Filters:   q.Spec.Filters,
		Since:     deref(q.Spec.Since),
		Until:     deref(q.Spec.Until),
	}
	if q.Spec.Limit != nil {
		req.Limit = int(*q.Spec.Limit)
	}
	rows, err := r.Client.Aggregate(ctx, tok, req)
	if err != nil {
		return nil, failure(err)
	}
	return rows, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func toVirtual(e Event) virtual.Record {
	data := map[string]any{
		"zoneId":        e.ZoneID,
		"triggeredBy":   e.TriggeredBy,
		"triggeredById": e.TriggeredByID,
		"action":        e.Action,
		"sourceIp":      e.SourceIP,
		"requestPath":   e.RequestPath,
		"occurredAt":    e.OccurredAt.UTC().Format(standard.TimestampMillis),
	}
	if e.TriggeredByName != "" {
		data["triggeredByName"] = e.TriggeredByName
	}
	if e.RayID != "" {
		data[model.FieldRayID] = e.RayID
	}
	if e.Enforced != nil {
		data[model.FieldEnforced] = *e.Enforced
	}
	return virtual.Record{
		ID:        e.ID,
		Data:      data,
		Version:   1,
		CreatedAt: e.IngestedAt,
		UpdatedAt: e.IngestedAt,
	}
}

// NewBackend serves the entity: readable through the entity's own grant (every zone) or through
// the events resource on some zones. perms is metap's PermissionService.
func NewBackend(
	client *Client,
	signer *jwks.TokenSigner,
	perms virtual.ScopeResolver,
) (action.Backend, error) {
	entity, err := virtual.Declare(
		SecurityEventEntity(),
		&SecurityEventRepository{
			Client: client,
			Tokens: &ReadTokens{
				Signer: signer,
				Tenant: uuid.MustParse(model.SingleTenantID),
			},
		},
		virtual.AccessAny(
			virtual.AccessByEntity(),
			virtual.AccessByResource(EventsResource, "read"),
		),
	)
	if err != nil {
		return nil, err
	}
	return virtual.New(perms, entity)
}
