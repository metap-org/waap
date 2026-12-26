package account_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/waap/m-management/mocks/accountmock"
	"github.com/metap-org/waap/m-management/zones/account"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errDown = errors.New("down")

func TestApproverStatusSaysWhenFourEyesIsShort(t *testing.T) {
	f := newFixture(t)
	svc := account.NewService(f.records, f.approvers)
	f.approvers.EXPECT().CountApprovers(any1, f.id, f.who).Return(1, nil)

	got, err := svc.ApproverStatus(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, account.ApproverStatus{ChangeControl: "off", Approvers: 1, Needed: 1}, got)

	f.records.Store(model.Accounts, f.id, map[string]any{
		"changeControl":       "fourEyes",
		"approversShortSince": "2026-12-20T00:00:00.000Z",
	})
	got, err = svc.ApproverStatus(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.True(t, got.Short)
	assert.Equal(t, 2, got.Needed)
	assert.Equal(t, "2026-12-20T00:00:00.000Z", got.ShortSince)

	f.records.Store(model.Accounts, f.id, map[string]any{})
	got, err = account.NewService(f.records, nil).ApproverStatus(t.Context(), f.who, f.id)
	require.NoError(t, err)
	assert.Equal(t, "off", got.ChangeControl, "unset reads as off")

	_, err = svc.ApproverStatus(t.Context(), f.who, uuid.New())
	assert.Equal(t, 404, actiontest.Status(err))
	f.approvers.EXPECT().CountApprovers(any1, any1, any1).Unset()
	f.approvers.EXPECT().CountApprovers(any1, any1, any1).Return(0, errDown)
	_, err = svc.ApproverStatus(t.Context(), f.who, f.id)
	assert.ErrorIs(t, err, errDown)
}

func TestTheWatchFieldsAreTheSystems(t *testing.T) {
	f := newFixture(t)
	stamp := []byte(`"2026-12-20T00:00:00.000Z"`)
	assert.Equal(t, 422, f.create(t, map[string]json.RawMessage{"approversShortSince": stamp}))
	assert.Equal(
		t,
		200,
		f.create(t, map[string]json.RawMessage{"approversShortSince": []byte("null")}),
	)
	assert.Equal(t, 422, f.update(t, map[string]json.RawMessage{"approversNotifiedAt": stamp}))
	f.records.Store(
		model.Accounts,
		f.id,
		map[string]any{"approversNotifiedAt": "2026-12-20T00:00:00.000Z"},
	)
	assert.Equal(t, 200, f.update(t, map[string]json.RawMessage{"approversNotifiedAt": stamp}),
		"sent back as it was read")
	f.records.FailReads("get", model.Accounts)
	assert.Equal(t, 500, f.update(t, map[string]json.RawMessage{"approversNotifiedAt": stamp}))
}

type mailer struct {
	off  bool
	err  error
	sent []string
}

func (m *mailer) Configured() bool { return !m.off }

func (m *mailer) Send(_ context.Context, to, _, body string) error {
	m.sent = append(m.sent, to+"|"+body)
	return m.err
}

type emails map[uuid.UUID]string

func (e emails) EmailOf(_ context.Context, id uuid.UUID) (string, error) {
	if id == uuid.Nil {
		return "", errDown
	}
	return e[id], nil
}

type watchFixture struct {
	account.Watch
	records   *actiontest.Records
	approvers *accountmock.Approvers
	mail      *mailer
	id        uuid.UUID
	alice     uuid.UUID
	now       time.Time
}

func newWatch(t *testing.T) *watchFixture {
	w := &watchFixture{
		records:   &actiontest.Records{},
		approvers: accountmock.NewApprovers(t),
		mail:      &mailer{},
		id:        uuid.New(),
		alice:     uuid.New(),
		now:       time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC),
	}
	w.records.Store(model.Accounts, w.id, map[string]any{
		"name":          "Shop",
		"status":        model.AccountActive,
		"changeControl": model.ChangeControlFourEyes,
	})
	w.Watch = account.Watch{
		Records:   w.records,
		Approvers: w.approvers,
		Mail:      w.mail,
		Emails:    emails{w.alice: "alice@shop.test"},
		PortalURL: "https://portal.test/",
	}
	return w
}

func (w *watchFixture) run(t *testing.T, at time.Time) account.WatchResult {
	t.Helper()
	out, err := w.Run(t.Context(), actiontest.Caller("admin"), at)
	require.NoError(t, err)
	return out
}

func (w *watchFixture) field(name string) string {
	var s string
	_ = json.Unmarshal(w.records.Stored[w.id].Data[name], &s)
	return s
}

func TestAnAccountShortOfApproversIsMarkedAndToldWeekly(t *testing.T) {
	w := newWatch(t)
	w.approvers.EXPECT().
		ApproverIDs(any1, w.id, any1).
		Return([]uuid.UUID{w.alice, uuid.New()}, nil).
		Once()
	assert.Equal(t, account.WatchResult{}, w.run(t, w.now), "two approvers: nothing to say")

	w.approvers.EXPECT().ApproverIDs(any1, w.id, any1).Return([]uuid.UUID{w.alice}, nil)
	assert.Equal(t, account.WatchResult{Short: 1, Notified: 1}, w.run(t, w.now))
	require.Len(t, w.mail.sent, 1)
	assert.Contains(t, w.mail.sent[0], "alice@shop.test|")
	assert.Contains(t, w.mail.sent[0], "only 1 person may approve")
	assert.Contains(t, w.mail.sent[0], "https://portal.test/accounts")
	assert.NotEmpty(t, w.field("approversShortSince"))
	since := w.field("approversShortSince")

	assert.Equal(
		t,
		account.WatchResult{Short: 1},
		w.run(t, w.now.Add(24*time.Hour)),
		"told this week",
	)
	assert.Len(t, w.mail.sent, 1)
	assert.Equal(t, account.WatchResult{Short: 1, Notified: 1}, w.run(t, w.now.Add(8*24*time.Hour)))
	assert.Equal(t, since, w.field("approversShortSince"), "since stays the first day")
}

func TestASecondApproverClearsTheMark(t *testing.T) {
	w := newWatch(t)
	w.records.Store(model.Accounts, w.id, map[string]any{
		"name":                "Shop",
		"status":              model.AccountActive,
		"changeControl":       model.ChangeControlFourEyes,
		"approversShortSince": "2026-12-20T00:00:00.000Z",
		"approversNotifiedAt": "2026-12-20T00:00:00.000Z",
	})
	w.approvers.EXPECT().ApproverIDs(any1, w.id, any1).Return([]uuid.UUID{w.alice, uuid.New()}, nil)
	assert.Equal(t, account.WatchResult{Restored: 1}, w.run(t, w.now))
	assert.Empty(t, w.field("approversShortSince"))
	assert.Empty(t, w.field("approversNotifiedAt"))
}

func TestWithoutMailOrAddressesTheMarkStillGoesOn(t *testing.T) {
	w := newWatch(t)
	w.mail.off = true
	w.approvers.EXPECT().ApproverIDs(any1, w.id, any1).Return(nil, nil)
	assert.Equal(t, account.WatchResult{Short: 1}, w.run(t, w.now))
	assert.NotEmpty(t, w.field("approversShortSince"))
	assert.Equal(
		t,
		account.WatchResult{Short: 1},
		w.run(t, w.now),
		"marked already, nothing to write",
	)

	w2 := newWatch(t)
	w2.Emails = nil
	w2.PortalURL = ""
	w2.approvers.EXPECT().ApproverIDs(any1, w2.id, any1).Return([]uuid.UUID{w2.alice}, nil)
	assert.Equal(t, 1, w2.run(t, w2.now).Notified)
	assert.Empty(t, w2.mail.sent)

	w4 := newWatch(t)
	w4.approvers.EXPECT().ApproverIDs(any1, w4.id, any1).Return([]uuid.UUID{uuid.New()}, nil)
	assert.Equal(t, 1, w4.run(t, w4.now).Notified)
	assert.Empty(t, w4.mail.sent, "an approver with no address is skipped")

	w3 := newWatch(t)
	w3.mail.err = errDown
	w3.approvers.EXPECT().ApproverIDs(any1, w3.id, any1).
		Return([]uuid.UUID{w3.alice, uuid.New()}, nil).Once()
	w3.approvers.EXPECT().
		ApproverIDs(any1, w3.id, any1).
		Return([]uuid.UUID{w3.alice, uuid.New()}[:1], nil)
	w3.run(t, w3.now)
	assert.Equal(t, 1, w3.run(t, w3.now).Notified, "a refused mail is logged")
}

func TestWatchFailuresAreReported(t *testing.T) {
	run := func(w *watchFixture) error {
		_, err := w.Run(t.Context(), actiontest.Caller("admin"), w.now)
		return err
	}
	w := newWatch(t)
	w.records.FailReads("list", model.Accounts)
	assert.Error(t, run(w))

	w = newWatch(t)
	w.approvers.EXPECT().ApproverIDs(any1, any1, any1).Return(nil, errDown)
	assert.ErrorIs(t, run(w), errDown)

	w = newWatch(t)
	w.approvers.EXPECT().ApproverIDs(any1, any1, any1).Return([]uuid.UUID{uuid.Nil}, nil)
	assert.ErrorIs(t, run(w), errDown, "the address book is down")

	w = newWatch(t)
	w.records.FailWrites(model.Accounts)
	w.approvers.EXPECT().ApproverIDs(any1, any1, any1).Return(nil, nil)
	assert.Error(t, run(w))
}

func TestTheWatchReadsEveryPage(t *testing.T) {
	w := newWatch(t)
	for range model.DefaultMaxListLimit {
		w.records.Store(model.Accounts, uuid.New(), map[string]any{
			"status":        model.AccountActive,
			"changeControl": model.ChangeControlFourEyes,
		})
	}
	w.approvers.EXPECT().
		ApproverIDs(any1, any1, any1).
		Return([]uuid.UUID{uuid.New(), uuid.New()}, nil)
	assert.Equal(t, account.WatchResult{}, w.run(t, w.now))
}
