// Layer: APP · service. Who could approve a change in an account, and telling them when they are
// too few for four-eyes (docs/delivery/management/03-change-requests.md, "Chưa chặn").

package account

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/waap/m-management/zones/internal/jx"
	"github.com/metap-org/waap/model"
)

// ApproverStatus is what approverStatus answers.
type ApproverStatus struct {
	ChangeControl string `json:"changeControl"`
	// Approvers counts the active people who may change the account's rules.
	Approvers int `json:"approvers"`
	// Needed is how many the change control needs (two for four-eyes, else one).
	Needed int `json:"needed"`
	// Short: under four-eyes with fewer than two, so change requests wait for nobody.
	Short      bool   `json:"short"`
	ShortSince string `json:"shortSince,omitempty"`
}

// ApproverStatus is the action approverStatus: the caller must be able to read the account.
func (s *Service) ApproverStatus(
	ctx context.Context,
	who *permission.RequestContext,
	id uuid.UUID,
) (ApproverStatus, error) {
	got, err := s.records.Get(ctx, model.Accounts, id, who)
	if err != nil {
		return ApproverStatus{}, err
	}
	mode, _ := jx.AsString(got.Record.Data[model.FieldChangeControl])
	if mode == "" {
		mode = model.ChangeControlOff
	}
	out := ApproverStatus{
		ChangeControl: mode,
		Needed:        1,
	}
	if mode == model.ChangeControlFourEyes {
		out.Needed = model.FourEyesApprovers
	}
	if s.approvers != nil {
		if out.Approvers, err = s.approvers.CountApprovers(ctx, id, who); err != nil {
			return ApproverStatus{}, err
		}
	}
	out.Short = mode == model.ChangeControlFourEyes && out.Approvers < out.Needed
	if out.Short {
		out.ShortSince, _ = jx.AsString(got.Record.Data[model.FieldApproversShortSince])
	}
	return out, nil
}

// Mailer sends one plain-text email (metap's mail.Mailer).
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, to, subject, body string) error
}

// Emails finds a member's address; "" when there is none.
type Emails interface {
	EmailOf(ctx context.Context, member uuid.UUID) (string, error)
}

// Watch is the system's pass over the accounts under four-eyes: one that has fewer than two people
// who could approve is marked (approversShortSince) and the people left are told, once every
// FourEyesNoticeDays; one that has two again is unmarked. Switching to review stays the account
// admin's decision: the watch never changes the control.
type Watch struct {
	Records   action.Backend
	Approvers Approvers
	Mail      Mailer
	Emails    Emails
	PortalURL string
}

// WatchResult is what a pass did.
type WatchResult struct {
	Short    int `json:"short"`
	Notified int `json:"notified"`
	Restored int `json:"restored"`
}

// Run makes one pass at now, as rc (the system).
func (w Watch) Run(
	ctx context.Context,
	rc *permission.RequestContext,
	now time.Time,
) (WatchResult, error) {
	var out WatchResult
	for offset := int64(0); ; offset += model.DefaultMaxListLimit {
		res, err := w.Records.List(ctx, model.Accounts, query.ListInput{
			Limit:  model.DefaultMaxListLimit,
			Offset: offset,
			Filters: [][2]string{
				{model.FieldChangeControl, model.ChangeControlFourEyes},
				{model.FieldStatus, model.AccountActive},
			},
		}, rc)
		if err != nil {
			return out, err
		}
		for _, account := range res.Data {
			if err := w.check(ctx, rc, account, now, &out); err != nil {
				return out, err
			}
		}
		if len(res.Data) < model.DefaultMaxListLimit {
			return out, nil
		}
	}
}

func (w Watch) check(
	ctx context.Context,
	rc *permission.RequestContext,
	account action.Record,
	now time.Time,
	out *WatchResult,
) error {
	ids, err := w.Approvers.ApproverIDs(ctx, account.ID, rc)
	if err != nil {
		return err
	}
	since, _ := jx.AsString(account.Data[model.FieldApproversShortSince])
	if len(ids) >= model.FourEyesApprovers {
		if since == "" {
			return nil
		}
		out.Restored++
		return w.mark(ctx, rc, account, action.Object{
			model.FieldApproversShortSince: json.RawMessage("null"),
			model.FieldApproversNotifiedAt: json.RawMessage("null"),
		})
	}
	out.Short++
	stamp := jx.String(now.UTC().Format(standard.TimestampMillis))
	change := action.Object{}
	if since == "" {
		change[model.FieldApproversShortSince] = stamp
	}
	last, _ := jx.AsString(account.Data[model.FieldApproversNotifiedAt])
	told, err := time.Parse(time.RFC3339, last)
	due := err != nil || now.Sub(told) >= time.Duration(model.FourEyesNoticeDays)*24*time.Hour
	if due && w.Mail != nil && w.Mail.Configured() {
		if err := w.tell(ctx, account, ids); err != nil {
			return err
		}
		change[model.FieldApproversNotifiedAt] = stamp
		out.Notified++
	}
	if len(change) == 0 {
		return nil
	}
	return w.mark(ctx, rc, account, change)
}

func (w Watch) mark(
	ctx context.Context,
	rc *permission.RequestContext,
	account action.Record,
	change action.Object,
) error {
	_, err := w.Records.Update(ctx, model.Accounts, account.ID, account.Version, change, rc, nil)
	return err
}

// tell emails each person who could still approve: they are the ones whose changes now wait. With
// nobody left, there is no one in the account to tell (the operator sees it on the Accounts page).
func (w Watch) tell(ctx context.Context, account action.Record, ids []uuid.UUID) error {
	name, _ := jx.AsString(account.Data[model.FieldName])
	subject := fmt.Sprintf("WAAP: %s needs a second approver", name)
	var b strings.Builder
	fmt.Fprintf(&b, "The account %s requires two-person approval, but only %d person may approve "+
		"changes to its rules. Change requests submitted there wait until someone else can approve "+
		"them.\n\nAdd a second person who may change rules, or switch the account to review.\n",
		name, len(ids))
	if w.PortalURL != "" {
		fmt.Fprintf(&b, "%s/accounts\n", strings.TrimRight(w.PortalURL, "/"))
	}
	for _, id := range ids {
		if w.Emails == nil {
			return nil
		}
		to, err := w.Emails.EmailOf(ctx, id)
		if err != nil {
			return err
		}
		if to == "" {
			continue
		}
		if err := w.Mail.Send(ctx, to, subject, b.String()); err != nil {
			slog.WarnContext(ctx, "four-eyes notice not sent", "account_id", account.ID,
				standard.LogError, err)
		}
	}
	return nil
}
