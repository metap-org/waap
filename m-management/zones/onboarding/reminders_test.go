package onboarding_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/onboarding"
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errDown = errors.New("down")

// mailer remembers what it sent.
type mailer struct {
	off  bool
	err  error
	sent []mail
}

type mail struct{ to, subject, body string }

var _ onboarding.Mailer = (*mailer)(nil)

func (m *mailer) Configured() bool { return !m.off }

func (m *mailer) Send(_ context.Context, to, subject, body string) error {
	m.sent = append(m.sent, mail{to, subject, body})
	return m.err
}

// emails knows one address per member.
type emails struct {
	known map[uuid.UUID]string
	err   error
}

var _ onboarding.Emails = (*emails)(nil)

func (e *emails) EmailOf(_ context.Context, member uuid.UUID) (string, error) {
	return e.known[member], e.err
}

// remover records which zones it removed.
type remover struct {
	err     error
	removed []uuid.UUID
}

var _ onboarding.Remover = (*remover)(nil)

func (r *remover) Remove(
	_ context.Context,
	_ *permission.RequestContext,
	id uuid.UUID,
) (zone.RemovedView, error) {
	r.removed = append(r.removed, id)
	return zone.RemovedView{}, r.err
}

type fixture struct {
	onboarding.Service
	records *actiontest.Records
	mail    *mailer
	emails  *emails
	zones   *remover
	owner   uuid.UUID
	created time.Time
	// creators: the fake forgets who created a record when it is written; metap does not.
	creators map[uuid.UUID]*uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records:  &actiontest.Records{},
		mail:     &mailer{},
		zones:    &remover{},
		owner:    uuid.New(),
		created:  time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		creators: map[uuid.UUID]*uuid.UUID{},
	}
	f.emails = &emails{known: map[uuid.UUID]string{f.owner: "owner@shop.test"}}
	f.Service = onboarding.Service{
		Records:   f.records,
		Zones:     f.zones,
		Mail:      f.mail,
		Emails:    f.emails,
		PortalURL: "https://portal.test/",
	}
	return f
}

// zone stores a pending zone created at f.created by f.owner (or nobody); verified says whether
// its domain is proved.
func (f *fixture) zone(verified bool, creator *uuid.UUID) uuid.UUID {
	domain, id := uuid.New(), uuid.New()
	f.records.Store(model.Domains, domain, map[string]any{
		"apexDomain":        "shop.test",
		"verificationToken": "waf-verify-123",
	})
	status := model.VerificationUnverified
	if verified {
		status = model.VerificationVerified
	}
	f.records.Store(model.Zones, id, map[string]any{
		"hostname":           "www.shop.test",
		"status":             model.ZoneStatusPending,
		"domainId":           domain.String(),
		"verificationStatus": status,
	})
	rec := f.records.Stored[id]
	rec.CreatedAt, rec.CreatedBy = f.created, creator
	f.records.Stored[id] = rec
	f.creators[id] = creator
	return id
}

func (f *fixture) at(t *testing.T, days float64) onboarding.Result {
	t.Helper()
	for id, creator := range f.creators {
		if rec, ok := f.records.Stored[id]; ok {
			rec.CreatedBy = creator
			f.records.Stored[id] = rec
		}
	}
	out, err := f.Run(t.Context(), actiontest.Caller("admin"),
		f.created.Add(time.Duration(days*24*float64(time.Hour))))
	require.NoError(t, err)
	return out
}

func (f *fixture) reminders(id uuid.UUID) int {
	var n int
	_ = json.Unmarshal(f.records.Stored[id].Data["onboardingReminders"], &n)
	return n
}

func TestAZoneLeftPendingIsRemindedOnDays1And3And7(t *testing.T) {
	f := newFixture()
	id := f.zone(false, &f.owner)

	assert.Equal(t, onboarding.Result{}, f.at(t, 0.5), "not a day old yet")
	assert.Equal(t, 1, f.at(t, 1.2).Reminded)
	require.Len(t, f.mail.sent, 1)
	first := f.mail.sent[0]
	assert.Equal(t, "owner@shop.test", first.to)
	assert.Contains(t, first.subject, "verify the domain of www.shop.test")
	assert.Contains(t, first.body, "_waf-verify.shop.test TXT waf-verify-123")
	assert.Contains(t, first.body, "within 12 more days")
	assert.Contains(t, first.body, "https://portal.test/onboarding?zone="+id.String())
	assert.Equal(t, 1, f.reminders(id))

	assert.Equal(t, onboarding.Result{}, f.at(t, 2), "day 1 was already sent")
	assert.Equal(t, 1, f.at(t, 3.1).Reminded)
	assert.Equal(t, 1, f.at(t, 7.5).Reminded)
	assert.Equal(t, onboarding.Result{}, f.at(t, 10), "three reminders, no more")
	assert.Len(t, f.mail.sent, 3)
	assert.Equal(t, 3, f.reminders(id))
}

func TestAZoneFoundLateGetsOneReminderNotThree(t *testing.T) {
	f := newFixture()
	id := f.zone(false, &f.owner)
	assert.Equal(t, 1, f.at(t, 5).Reminded)
	assert.Len(t, f.mail.sent, 1)
	assert.Equal(t, 2, f.reminders(id), "days 1 and 3 are both behind it")
}

func TestAVerifiedZoneIsAskedToActivateAndNeverExpires(t *testing.T) {
	f := newFixture()
	f.zone(true, &f.owner)
	assert.Equal(t, 1, f.at(t, 1.5).Reminded)
	assert.Contains(t, f.mail.sent[0].subject, "finish setting up www.shop.test")
	assert.Contains(t, f.mail.sent[0].body, "point its DNS at the edge")
	assert.Equal(t, 0, f.at(t, 30).Expired)
	assert.Empty(t, f.zones.removed)
}

func TestAnUnprovedClaimIsGivenUpAfter14Days(t *testing.T) {
	f := newFixture()
	id := f.zone(false, &f.owner)
	out := f.at(t, 14.1)
	assert.Equal(t, 1, out.Expired)
	assert.Equal(t, []uuid.UUID{id}, f.zones.removed)
	require.Len(t, f.mail.sent, 1)
	assert.Contains(t, f.mail.sent[0].subject, "www.shop.test was removed")
	assert.Contains(t, f.mail.sent[0].body, "restore it for 30 days")
	assert.Contains(t, f.mail.sent[0].body, "https://portal.test/zones")
}

func TestWithoutMailNothingIsMarkedButClaimsStillExpire(t *testing.T) {
	f := newFixture()
	f.mail.off = true
	young, old := f.zone(false, &f.owner), uuid.Nil
	f.created = f.created.Add(-20 * 24 * time.Hour)
	old = f.zone(false, &f.owner)
	f.created = f.created.Add(20 * 24 * time.Hour)
	out := f.at(t, 2)
	assert.Equal(t, onboarding.Result{Expired: 1}, out)
	assert.Equal(t, []uuid.UUID{old}, f.zones.removed)
	assert.Empty(t, f.mail.sent)
	assert.Equal(t, 0, f.reminders(young), "a reminder that could not go is not counted")
}

func TestAZoneWithNobodyToRemindIsMarkedAnyway(t *testing.T) {
	f := newFixture()
	system := f.zone(false, nil)
	gone := uuid.New()
	left := f.zone(false, &gone)
	out := f.at(t, 1.5)
	assert.Equal(t, onboarding.Result{NoRecipient: 2}, out)
	assert.Equal(t, 1, f.reminders(system))
	assert.Equal(t, 1, f.reminders(left))
	assert.Empty(t, f.mail.sent)

	f.Emails = nil
	f.created = f.created.Add(-20 * 24 * time.Hour)
	f.zone(false, &f.owner)
	assert.Equal(t, 1, f.at(t, 21).Expired, "no address book: removed, nobody told")
	assert.Empty(t, f.mail.sent)
}

func TestNoLinkWithoutAPortalAddressAndNoRecordWithoutADomain(t *testing.T) {
	f := newFixture()
	f.PortalURL = ""
	id := f.zone(false, &f.owner)
	rec := f.records.Stored[id]
	rec.Data["domainId"] = json.RawMessage(`"not-an-id"`)
	f.records.Stored[id] = rec
	f.at(t, 1.5)
	assert.NotContains(t, f.mail.sent[0].body, "TXT")
	assert.NotContains(t, f.mail.sent[0].body, "http")

	other := f.zone(false, &f.owner)
	domain := uuid.MustParse(jsonString(f.records.Stored[other].Data["domainId"]))
	delete(f.records.Stored, domain) // the domain is gone
	f.at(t, 1.5)
	assert.NotContains(t, f.mail.sent[1].body, "TXT")

	third := f.zone(false, &f.owner)
	domain = uuid.MustParse(jsonString(f.records.Stored[third].Data["domainId"]))
	f.records.Store(model.Domains, domain, map[string]any{"apexDomain": "shop.test"})
	f.at(t, 1.5)
	assert.NotContains(t, f.mail.sent[2].body, "TXT", "no token, nothing to add")
}

func TestAMailThatFailsIsLoggedAndTheReminderCounted(t *testing.T) {
	f := newFixture()
	f.mail.err = errDown
	id := f.zone(false, &f.owner)
	assert.Equal(t, 1, f.at(t, 1.5).Reminded)
	assert.Equal(t, 1, f.reminders(id))
	f.created = f.created.Add(-20 * 24 * time.Hour)
	f.zone(false, &f.owner)
	assert.Equal(t, 1, f.at(t, 21).Expired)
}

func TestEveryFailureIsReported(t *testing.T) {
	run := func(f *fixture, days float64) error {
		_, err := f.Run(context.Background(), actiontest.Caller("admin"),
			f.created.Add(time.Duration(days*24*float64(time.Hour))))
		return err
	}
	f := newFixture()
	f.zone(false, &f.owner)
	f.records.FailReads("list", model.Zones)
	assert.Error(t, run(f, 2))

	f = newFixture()
	f.zone(false, &f.owner)
	f.records.FailReads("get", model.Domains)
	assert.Error(t, run(f, 2))

	f = newFixture()
	f.zone(false, &f.owner)
	f.records.FailWrites(model.Zones)
	assert.Error(t, run(f, 2))

	f = newFixture()
	f.zone(false, &f.owner)
	f.emails.err = errDown
	assert.Error(t, run(f, 2))

	f = newFixture()
	f.zone(false, &f.owner)
	f.zones.err = errDown
	assert.Error(t, run(f, 15))

	f = newFixture()
	f.zone(false, &f.owner)
	f.emails.err = errDown
	assert.Error(t, run(f, 15), "after removing, the address could not be read")
}

// paged answers the first list with a cursor, to walk the pages.
type paged struct {
	*actiontest.Records
	calls int
}

func (p *paged) List(
	ctx context.Context,
	entity string,
	in query.ListInput,
	rc *permission.RequestContext,
) (action.ListResult, error) {
	res, err := p.Records.List(ctx, entity, in, rc)
	if p.calls++; p.calls == 1 {
		next := "page-2"
		res.Page.NextCursor = &next
	} else {
		res.Data = nil // the second page is empty
	}
	return res, err
}

func TestEveryPageOfPendingZonesIsRead(t *testing.T) {
	f := newFixture()
	f.zone(false, &f.owner)
	p := &paged{Records: f.records}
	f.Records = p
	out := f.at(t, 1.5)
	assert.Equal(t, 2, p.calls)
	assert.Equal(t, 1, out.Reminded)
}

func jsonString(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}
