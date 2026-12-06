package zone

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/crud"
	"github.com/metap-org/metap/pkg/crud/crudmock"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// Unit tests of the zone service against metap's generated crudmock.RecordBackend: no database. The
// end-to-end behavior stays in ../zones_postgres_test.go.

func newZones(t *testing.T) (crud.RecordBackend, *crudmock.RecordBackend) {
	t.Helper()
	inner := crudmock.NewRecordBackend(t)
	return NewService(Deps{Records: inner}).Backend(), inner
}

func testRC() *permission.RequestContext {
	return &permission.RequestContext{TenantID: uuid.NewString(), UserID: uuid.NewString(), Roles: []string{"admin"}, HasRoles: true}
}

func obj(t *testing.T, pairs map[string]any) crud.JsonObject {
	t.Helper()
	out := crud.JsonObject{}
	for k, v := range pairs {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		out[k] = b
	}
	return out
}

func TestCreateZoneReusesTheExistingDomainForItsApex(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	expectDefaultAccount(inner, rc)
	domainID := uuid.New()

	inner.EXPECT().List(mock.Anything, "waf.domains", mock.MatchedBy(func(in query.ListInput) bool {
		return len(in.Filters) == 1 && in.Filters[0] == [2]string{"apexDomain", "example.com"}
	}), rc).Return(crud.ListResult{Data: []crud.RecordDto{{ID: domainID}}}, nil)
	inner.EXPECT().Create(mock.Anything, "waf.zones", mock.MatchedBy(func(data crud.JsonObject) bool {
		return string(data["domainId"]) == `"`+domainID.String()+`"`
	}), rc, (*string)(nil)).Return(crud.RecordDto{ID: uuid.New()}, nil)

	_, err := g.Create(context.Background(), "waf.zones", obj(t, map[string]any{"hostname": "shop.example.com"}), rc, nil)
	require.NoError(t, err)
}

func expectDefaultAccount(inner *crudmock.RecordBackend, rc *permission.RequestContext) {
	inner.EXPECT().List(mock.Anything, "waf.accounts", mock.Anything, rc).
		Return(crud.ListResult{Data: []crud.RecordDto{{ID: uuid.New()}}}, nil)
}

func TestCreateZoneUnderAVerifiedDomainStartsVerified(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	expectDefaultAccount(inner, rc)
	domainID := uuid.New()

	inner.EXPECT().List(mock.Anything, "waf.domains", mock.Anything, rc).Return(crud.ListResult{Data: []crud.RecordDto{{
		ID: domainID, Data: obj(t, map[string]any{"verificationStatus": "verified"}),
	}}}, nil)
	inner.EXPECT().Create(mock.Anything, "waf.zones", mock.MatchedBy(func(data crud.JsonObject) bool {
		return string(data["verificationStatus"]) == `"verified"`
	}), rc, (*string)(nil)).Return(crud.RecordDto{ID: uuid.New()}, nil)

	_, err := g.Create(context.Background(), "waf.zones", obj(t, map[string]any{"hostname": "www.example.com"}), rc, nil)
	require.NoError(t, err)
}

func TestCreateZoneUnderAnUnverifiedDomainDoesNotMarkItVerified(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	expectDefaultAccount(inner, rc)

	inner.EXPECT().List(mock.Anything, "waf.domains", mock.Anything, rc).Return(crud.ListResult{Data: []crud.RecordDto{{
		ID: uuid.New(), Data: obj(t, map[string]any{"verificationStatus": "unverified"}),
	}}}, nil)
	inner.EXPECT().Create(mock.Anything, "waf.zones", mock.MatchedBy(func(data crud.JsonObject) bool {
		_, set := data["verificationStatus"]
		return !set
	}), rc, (*string)(nil)).Return(crud.RecordDto{ID: uuid.New()}, nil)

	_, err := g.Create(context.Background(), "waf.zones", obj(t, map[string]any{"hostname": "www.example.com"}), rc, nil)
	require.NoError(t, err)
}

func TestCreateZoneCreatesAnUnverifiedDomainWhenNoneExists(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	expectDefaultAccount(inner, rc)
	newDomainID := uuid.New()

	inner.EXPECT().List(mock.Anything, "waf.domains", mock.Anything, rc).Return(crud.ListResult{Data: []crud.RecordDto{}}, nil)
	inner.EXPECT().Create(mock.Anything, "waf.domains", mock.MatchedBy(func(data crud.JsonObject) bool {
		return string(data["apexDomain"]) == `"example.com"` && string(data["verificationStatus"]) == `"unverified"`
	}), rc, (*string)(nil)).Return(crud.RecordDto{ID: newDomainID}, nil)
	inner.EXPECT().Create(mock.Anything, "waf.zones", mock.MatchedBy(func(data crud.JsonObject) bool {
		return string(data["domainId"]) == `"`+newDomainID.String()+`"`
	}), rc, (*string)(nil)).Return(crud.RecordDto{ID: uuid.New()}, nil)

	_, err := g.Create(context.Background(), "waf.zones", obj(t, map[string]any{"hostname": "example.com"}), rc, nil)
	require.NoError(t, err)
}

func TestCreateZoneSurfacesADomainLookupFailureAsIs(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	inner.EXPECT().List(mock.Anything, "waf.domains", mock.Anything, rc).
		Return(crud.ListResult{}, crud.NewServiceError(403, "forbidden"))

	_, err := g.Create(context.Background(), "waf.zones", obj(t, map[string]any{"hostname": "example.com"}), rc, nil)
	se, ok := crud.AsServiceError(err)
	require.True(t, ok, "got %v", err)
	assert.EqualValues(t, 403, se.Status)
	assert.Equal(t, "forbidden", se.Code)
}

func TestCreateZoneWithoutHostnameIsLeftToTheRealValidation(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	data := obj(t, map[string]any{"name": "no hostname"})
	inner.EXPECT().Create(mock.Anything, "waf.zones", data, rc, (*string)(nil)).
		Return(crud.RecordDto{}, crud.NewServiceErrorFields(400, "validation_failed", map[string][]string{"hostname": {"required"}}))

	_, err := g.Create(context.Background(), "waf.zones", data, rc, nil)
	se, ok := crud.AsServiceError(err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, []string{"required"}, se.FieldErrors["hostname"])
}

func TestDeleteZoneIsBlockedByWhatStillReferencesIt(t *testing.T) {
	for _, blocking := range []string{"waf.scan_jobs", "waf.incidents"} {
		g, inner := newZones(t) // inner.Delete must not be reached
		rc := testRC()
		for _, entity := range []string{"waf.scan_jobs", "waf.incidents"} {
			result := crud.ListResult{}
			if entity == blocking {
				result.Data = []crud.RecordDto{{ID: uuid.New()}}
			}
			inner.EXPECT().List(mock.Anything, entity, mock.Anything, rc).Return(result, nil).Maybe()
		}

		_, err := g.Delete(context.Background(), "waf.zones", uuid.New(), 1, rc, nil)
		se, ok := crud.AsServiceError(err)
		require.True(t, ok, "got %v", err)
		assert.EqualValues(t, 409, se.Status, blocking)
		assert.Equal(t, "record_referenced", se.Code, blocking)
		assert.Contains(t, se.Message, blocking)
	}
}

func TestDeleteZoneGoesThroughWhenNothingReferencesIt(t *testing.T) {
	g, inner := newZones(t)
	rc := testRC()
	id := uuid.New()
	inner.EXPECT().List(mock.Anything, mock.Anything, mock.Anything, rc).Return(crud.ListResult{}, nil)
	inner.EXPECT().Delete(mock.Anything, "waf.zones", id, int32(1), rc, (*string)(nil)).Return(crud.RecordDto{ID: id}, nil)

	_, err := g.Delete(context.Background(), "waf.zones", id, 1, rc, nil)
	require.NoError(t, err)
}
