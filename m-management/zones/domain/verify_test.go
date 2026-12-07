package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/zones/netcheck"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dohAnswering is a DNS-over-HTTPS resolver that answers every TXT question with txt.
func dohAnswering(t *testing.T, txt ...string) netcheck.Config {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answers := []map[string]string{}
		for _, v := range txt {
			answers = append(answers, map[string]string{"data": `"` + v + `"`})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Answer": answers})
	}))
	t.Cleanup(srv.Close)
	return netcheck.Config{DoHURL: srv.URL}
}

// domainFixture is a domain record with two zones under it, as the service finds them.
type domainFixture struct {
	id      uuid.UUID
	zones   []uuid.UUID
	records *actiontest.Records
	sink    *actiontest.Sink
}

func newDomain(token string) domainFixture {
	f := domainFixture{
		id:      uuid.New(),
		zones:   []uuid.UUID{uuid.New(), uuid.New()},
		records: &actiontest.Records{},
		sink:    &actiontest.Sink{},
	}
	f.records.Store(
		model.Domains,
		f.id,
		map[string]any{"apexDomain": "example.com", "verificationToken": token},
	)
	f.records.Listed = map[string][]action.Record{model.Zones: {
		{
			ID:      f.zones[0],
			Entity:  model.Zones,
			Version: 4,
		},
		{ID: f.zones[1], Entity: model.Zones, Version: 7},
	}}
	return f
}

func (f domainFixture) verify(cfg netcheck.Config, in VerifyInput) (Verification, error) {
	return NewService(Deps{
		Records: f.records,
		Net:     cfg,
		Sink:    f.sink,
	}).Verify(context.Background(), actiontest.Caller("analyst"), f.id, in)
}

func TestVerifyMarksTheDomainAndItsZonesWhenTheTokenIsPublished(t *testing.T) {
	f := newDomain("tok-123")
	got, err := f.verify(dohAnswering(t, "tok-123"), VerifyInput{})
	require.NoError(t, err)

	assert.True(t, got.OwnershipVerified)
	require.Len(t, f.records.Writes, 3, "the domain, then each of its zones")
	assert.Equal(t, model.Domains, f.records.Writes[0].Entity)
	assert.Equal(t, f.id, f.records.Writes[0].ID)
	assert.JSONEq(t, `"verified"`, string(f.records.Writes[0].Data[model.FieldVerificationStatus]))
	assert.JSONEq(t, `"dnsTxt"`, string(f.records.Writes[0].Data[model.FieldVerificationMethod]))
	assert.ElementsMatch(t, f.zones, []uuid.UUID{f.records.Writes[1].ID, f.records.Writes[2].ID})

	require.Len(t, f.sink.Entries, 1, "the verification is audited")
	assert.Equal(t, "domain.ownership_verified", *f.sink.Entries[0].TransitionAction)
}

func TestVerifyWritesNothingWhenTheTokenIsNotThere(t *testing.T) {
	f := newDomain("tok-123")
	got, err := f.verify(dohAnswering(t, "someone-elses-token"), VerifyInput{})
	require.NoError(t, err)

	assert.False(t, got.OwnershipVerified)
	assert.Empty(t, f.records.Writes)
	assert.Empty(t, f.sink.Entries)
	assert.Equal(t, f.id, got.Domain.ID, "the answer still carries the domain as it is")
}

func TestVerifyNeverTrustsAnEmptyToken(t *testing.T) {
	f := newDomain("") // the domain has no verification token
	got, err := f.verify(dohAnswering(t, ""), VerifyInput{})
	require.NoError(t, err)
	assert.False(t, got.OwnershipVerified)
	assert.Empty(t, f.records.Writes)
}

func TestVerifyRefusesAMethodItDoesNotKnow(t *testing.T) {
	f := newDomain("tok-123")
	_, err := f.verify(dohAnswering(t), VerifyInput{Method: "carrierPigeon"})
	se, ok := action.AsError(err)
	require.True(t, ok)
	assert.EqualValues(t, http.StatusUnprocessableEntity, se.Status)
	assert.Contains(t, se.FieldErrors, "method")
	assert.Empty(t, f.records.Writes)
}

func TestVerifyRefusesADomainWithoutAnApexDomain(t *testing.T) {
	f := newDomain("tok-123")
	f.records.Store(model.Domains, f.id, map[string]any{"verificationToken": "tok-123"})
	_, err := f.verify(dohAnswering(t, "tok-123"), VerifyInput{})
	se, ok := action.AsError(err)
	require.True(t, ok)
	assert.EqualValues(t, http.StatusBadRequest, se.Status)
}

// One zone that cannot be updated must not stop the others, and must not undo the domain.
func TestVerifyKeepsGoingWhenOneZoneCannotBeMarked(t *testing.T) {
	f := newDomain("tok-123")
	f.records.FailWrite = func(w actiontest.Write) error {
		if w.ID == f.zones[0] {
			return errors.New("zone is locked")
		}
		return nil
	}
	got, err := f.verify(dohAnswering(t, "tok-123"), VerifyInput{})
	require.NoError(t, err, "the domain is verified even though one zone could not be marked")
	assert.True(t, got.OwnershipVerified)

	var written []uuid.UUID
	for _, w := range f.records.Writes {
		written = append(written, w.ID)
	}
	assert.ElementsMatch(t, []uuid.UUID{f.id, f.zones[1]}, written)
}

func TestVerifyFailsAsAWholeWhenTheDomainItselfCannotBeUpdated(t *testing.T) {
	f := newDomain("tok-123")
	f.records.FailWrite = func(w actiontest.Write) error {
		if w.Entity == model.Domains {
			return action.NewError(http.StatusConflict, "version_conflict", "")
		}
		return nil
	}
	_, err := f.verify(dohAnswering(t, "tok-123"), VerifyInput{})
	se, ok := action.AsError(err)
	require.True(t, ok)
	assert.EqualValues(t, http.StatusConflict, se.Status)
	assert.Empty(t, f.sink.Entries, "nothing is audited for a verification that did not happen")
}

// The caller cannot say which token to look for (a TXT value already published under _waf-verify
// would otherwise prove a domain), and a field the input does not have is an error, not ignored.
func TestVerifyRefusesInputItDoesNotHave(t *testing.T) {
	for name, input := range map[string]string{"a token": `{"input":{"expectedToken":"x"}}`, "a typo": `{"input":{"methd":"dnsTxt"}}`} {
		t.Run(name, func(t *testing.T) {
			f := newDomain("tok-123")
			h := &handler{domains: NewService(Deps{
				Records: f.records,
				Net:     dohAnswering(t, "x"),
				Sink:    f.sink,
			})}
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(input))
			req.SetPathValue("id", f.id.String())
			rec := httptest.NewRecorder()
			h.verifyDNS(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Empty(t, f.records.Writes)
		})
	}
}
