// Layer: APP · service. Reminds about a zone left half set up, and lets an unproved claim go
// (UC-28, F2.7.6, F2.1.8, docs/delivery/management/15-nhac-onboarding.md).

// Package onboarding is the system's side of onboarding: a periodic pass over the zones still
// pending. Each is reminded about on days 1, 3 and 7 after it was created, by email to the member who
// created it, naming the step it stopped at; one whose domain is still unverified after 14 days is
// removed (the hostname and the apex's claim are freed, and the zone stays restorable for 30 days).
package onboarding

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
	"github.com/metap-org/waap/m-management/zones/zone"
	"github.com/metap-org/waap/model"
)

// Mailer sends one plain-text email; metap's mail.Mailer is the implementation.
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, to, subject, body string) error
}

// Emails finds a member's email address; "" when the member is gone.
type Emails interface {
	EmailOf(ctx context.Context, member uuid.UUID) (string, error)
}

// Remover removes a zone the way its account would (zone.Service).
type Remover interface {
	Remove(
		ctx context.Context,
		who *permission.RequestContext,
		id uuid.UUID,
	) (zone.RemovedView, error)
}

// Service is the pass.
type Service struct {
	Records action.Backend
	Zones   Remover
	Mail    Mailer
	Emails  Emails
	// PortalURL is where people reach the portal (PUBLIC_APP_URL); "" leaves the link out.
	PortalURL string
}

// Result is what a pass did.
type Result struct {
	Reminded int `json:"reminded"`
	// NoRecipient counts reminders that were due but had nobody to go to (the zone's creator is
	// gone, or the zone was made by the system); they are marked sent all the same.
	NoRecipient int `json:"noRecipient"`
	Expired     int `json:"expired"`
}

// maxPages bounds one pass: maxPages pages of the zone list.
const maxPages = 100

const day = 24 * time.Hour

// Run makes one pass at now, as rc (the system).
func (s Service) Run(
	ctx context.Context,
	rc *permission.RequestContext,
	now time.Time,
) (Result, error) {
	var out Result
	zones, err := s.pending(ctx, rc)
	if err != nil {
		return out, err
	}
	for _, z := range zones {
		age := now.Sub(z.CreatedAt)
		if !verified(z) && age >= time.Duration(model.OnboardingClaimDays)*day {
			if err := s.expire(ctx, rc, z); err != nil {
				return out, err
			}
			out.Expired++
			continue
		}
		due := 0
		for _, d := range model.OnboardingReminderDays {
			if age >= time.Duration(d)*day {
				due++
			}
		}
		if due <= sent(z) || !s.Mail.Configured() {
			continue
		}
		delivered, err := s.remind(ctx, rc, z, now)
		if err != nil {
			return out, err
		}
		if delivered {
			out.Reminded++
		} else {
			out.NoRecipient++
		}
		if _, err := s.Records.Update(ctx, model.Zones, z.ID, z.Version, action.Object{
			model.FieldOnboardingReminders:  json.RawMessage(fmt.Sprint(due)),
			model.FieldOnboardingRemindedAt: jx.String(now.UTC().Format(standard.TimestampMillis)),
		}, rc, nil); err != nil {
			return out, err
		}
	}
	return out, nil
}

// pending lists every zone still pending.
func (s Service) pending(
	ctx context.Context,
	rc *permission.RequestContext,
) ([]action.Record, error) {
	var out []action.Record
	var cursor *string
	for range maxPages {
		page, err := s.Records.List(ctx, model.Zones, query.ListInput{
			Limit:   model.DefaultMaxListLimit,
			Filters: [][2]string{{model.FieldStatus, model.ZoneStatusPending}},
			Cursor:  cursor,
		}, rc)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Data...)
		if page.Page.NextCursor == nil {
			break
		}
		cursor = page.Page.NextCursor
	}
	return out, nil
}

// remind emails the zone's creator about the step it stopped at. It reports false when there is no
// one to write to. A message the mail server refuses is logged, not retried: the next reminder
// (or the claim's expiry) follows anyway.
func (s Service) remind(
	ctx context.Context,
	rc *permission.RequestContext,
	z action.Record,
	now time.Time,
) (bool, error) {
	to, err := s.recipient(ctx, z)
	if err != nil || to == "" {
		return false, err
	}
	subject, body, err := s.message(ctx, rc, z, now)
	if err != nil {
		return false, err
	}
	if err := s.Mail.Send(ctx, to, subject, body); err != nil {
		slog.WarnContext(ctx, "onboarding reminder not sent", "zone_id", z.ID,
			standard.LogError, err)
	}
	return true, nil
}

// expire removes a zone whose domain was never proved, and tells its creator.
func (s Service) expire(ctx context.Context, rc *permission.RequestContext, z action.Record) error {
	if _, err := s.Zones.Remove(ctx, rc, z.ID); err != nil {
		return err
	}
	to, err := s.recipient(ctx, z)
	if err != nil || to == "" || !s.Mail.Configured() {
		return err
	}
	hostname := str(z, model.FieldHostname)
	body := fmt.Sprintf(
		"The domain of %s was not verified within %d days, so the zone was removed and the name is free "+
			"again.\n\nYou can restore it for %d days from the zone list, or add it again at any time.\n%s",
		hostname,
		model.OnboardingClaimDays,
		model.ZoneRestoreWindowDays,
		s.link("/zones"),
	)
	if err := s.Mail.Send(ctx, to, "WAAP: "+hostname+" was removed (domain not verified)",
		body); err != nil {
		slog.WarnContext(ctx, "onboarding expiry notice not sent", "zone_id", z.ID,
			standard.LogError, err)
	}
	return nil
}

func (s Service) recipient(ctx context.Context, z action.Record) (string, error) {
	if z.CreatedBy == nil || s.Emails == nil {
		return "", nil
	}
	return s.Emails.EmailOf(ctx, *z.CreatedBy)
}

// message is the reminder for the step the zone stopped at: proving the domain, or pointing DNS at
// the edge and activating it.
func (s Service) message(
	ctx context.Context,
	rc *permission.RequestContext,
	z action.Record,
	now time.Time,
) (string, string, error) {
	hostname := str(z, model.FieldHostname)
	link := s.link("/onboarding?zone=" + z.ID.String())
	if verified(z) {
		body := fmt.Sprintf(
			"%s is verified but not protected yet: point its DNS at the edge, then activate it.\n%s",
			hostname,
			link,
		)
		return "WAAP: finish setting up " + hostname, body, nil
	}
	left := int(time.Duration(model.OnboardingClaimDays)*day-now.Sub(z.CreatedAt)) / int(day)
	var b strings.Builder
	fmt.Fprintf(&b, "%s is waiting for its domain to be verified.\n\n", hostname)
	if record, value, err := s.proof(ctx, rc, z); err != nil {
		return "", "", err
	} else if record != "" {
		fmt.Fprintf(&b, "Add this DNS record, then press Verify in the portal:\n  %s TXT %s\n\n",
			record, value)
	}
	fmt.Fprintf(&b, "If it is not verified within %d more days, the zone is removed and the name "+
		"freed.\n%s", max(left, 1), link)
	return "WAAP: verify the domain of " + hostname, b.String(), nil
}

// proof is the TXT record that proves the zone's domain, from the domain itself.
func (s Service) proof(
	ctx context.Context,
	rc *permission.RequestContext,
	z action.Record,
) (string, string, error) {
	id, err := uuid.Parse(str(z, model.FieldDomainID))
	if err != nil {
		return "", "", nil
	}
	got, err := s.Records.Get(ctx, model.Domains, id, rc)
	if err != nil {
		if se, ok := action.AsError(err); ok && se.Status == 404 {
			return "", "", nil
		}
		return "", "", err
	}
	apex := str(got.Record, model.FieldApexDomain)
	token := str(got.Record, model.FieldVerificationToken)
	if apex == "" || token == "" {
		return "", "", nil
	}
	return "_waf-verify." + apex, token, nil
}

func (s Service) link(path string) string {
	if s.PortalURL == "" {
		return ""
	}
	return strings.TrimRight(s.PortalURL, "/") + path + "\n"
}

func verified(z action.Record) bool {
	return str(z, model.FieldVerificationStatus) == model.VerificationVerified
}

// sent is how many reminders the zone has had.
func sent(z action.Record) int {
	var n int
	_ = json.Unmarshal(z.Data[model.FieldOnboardingReminders], &n)
	return n
}

func str(r action.Record, field string) string {
	v, _ := jx.AsString(r.Data[field])
	return v
}
