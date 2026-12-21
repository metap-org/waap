// Layer: APP · adapter. Delivers a notification and records it.

package alerting

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	neturl "net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/auth/mail"
	"github.com/metap-org/metap/pkg/kit/safehttp"
	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

func channelsObject(raw json.RawMessage) map[string]json.RawMessage {
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	return obj
}

// Deliver actually delivers a notification. channels on an AlertPolicy is free-form JSON, so this
// reads it defensively: {"webhook": "https://..."} posts, {"email": "..."} mails one address.
//
// The webhook URL is the tenant's to choose, so it is also theirs to point at our own network: it
// goes through safehttp (public addresses only, no redirect, unless Config.AllowPrivateTargets) and
// must be https. What comes back in detail is a short code, never the transport error, so the
// answer cannot be used to map what is reachable from here.
func (c Config) Deliver(ctx context.Context, channels json.RawMessage, payload any) (bool, string) {
	obj := channelsObject(channels)
	if raw, ok := obj["webhook"]; ok {
		if url, ok := jsonAsString(raw); ok {
			if err := c.checkWebhookURL(url); err != nil {
				return false, "webhook refused: " + err.Error()
			}
			body, _ := json.Marshal(payload)
			req, _ := http.NewRequestWithContext(
				ctx,
				http.MethodPost,
				url,
				bytes.NewReader(body),
			) // checkWebhookURL parsed it
			req.Header.Set(standard.HeaderContentType, standard.MediaTypeJSON)
			resp, err := safehttp.NewClient(safehttp.Options{
				Timeout:      deliveryTimeout,
				AllowPrivate: c.AllowPrivateTargets,
			}).Do(req)
			if err != nil {
				if errors.Is(err, safehttp.ErrPrivateTarget) {
					return false, "webhook refused: the address is not public"
				}
				return false, "webhook unreachable"
			}
			defer resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return true, fmt.Sprintf("webhook %d", resp.StatusCode)
			}
			return false, fmt.Sprintf("webhook %d", resp.StatusCode)
		}
	}
	if raw, ok := obj["email"]; ok {
		if address, ok := jsonAsString(raw); ok {
			return c.mail(ctx, address, payload)
		}
	}
	return false, "no deliverable channel configured"
}

// mail sends the alert to one address. As for a webhook, detail never carries the transport error:
// that goes to the log.
func (c Config) mail(ctx context.Context, to string, payload any) (bool, string) {
	if c.Mail == nil || !c.Mail.Configured() {
		return false, "email is not configured on this server"
	}
	if !c.mayMail(to) {
		return false, "email refused: the address is not on an allowed domain"
	}
	subject, body := alertMail(payload)
	err := c.Mail.Send(ctx, to, subject, body)
	switch {
	case errors.Is(err, mail.ErrBadRecipient):
		return false, "email refused: not a single email address"
	case err != nil:
		slog.WarnContext(ctx, "alert email not sent", standard.LogError, err)
		return false, "email could not be sent"
	}
	return true, "email sent to " + to
}

// mayMail is whether to is on one of EmailDomains (any address when none are set).
func (c Config) mayMail(to string) bool {
	if len(c.EmailDomains) == 0 {
		return true
	}
	at := strings.LastIndex(to, "@")
	return at >= 0 && slices.Contains(c.EmailDomains, strings.ToLower(to[at+1:]))
}

// alertMail is the message for an alert's payload: what the webhook gets, one value a line.
func alertMail(payload any) (subject, body string) {
	fields, _ := payload.(map[string]any)
	subject = fmt.Sprintf("WAAP alert: %v", fields["policy"])
	var b strings.Builder
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		fmt.Fprintf(&b, "%s: %v\n", key, fields[key])
	}
	return subject, b.String()
}

// checkWebhookURL accepts an https URL with a host (http too, when private targets are allowed:
// development, where the receiver is a local mock).
func (c Config) checkWebhookURL(raw string) error {
	u, err := neturl.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("not a valid URL")
	}
	if u.Scheme != "https" && !(c.AllowPrivateTargets && u.Scheme == "http") {
		return errors.New("must be an https URL")
	}
	return nil
}

func channelName(channels json.RawMessage) string {
	obj := channelsObject(channels)
	if _, ok := obj["webhook"]; ok {
		return "webhook"
	}
	if _, ok := obj["email"]; ok {
		return "email"
	}
	return "none"
}

// maxDetail is how many characters of a delivery's detail the log keeps.
const maxDetail = 200

// recordNotification writes the delivery-log row every firing produces, sent or failed alike —
// an alert that failed to deliver is exactly the one an operator needs to find later.
func recordNotification(
	ctx context.Context,
	records action.Backend,
	rc *permission.RequestContext,
	policy action.Record,
	channel string,
	zoneID string,
	delivered bool,
	detail string,
) (uuid.UUID, error) {
	status := "failed"
	if delivered {
		status = "sent"
	}
	data := action.Object{
		model.FieldAlertPolicyID:  jsonStr(policy.ID.String()),
		model.FieldChannel:        jsonStr(channel),
		model.FieldDeliveryStatus: jsonStr(status),
		model.FieldTriggeredAt:    jsonStr(standard.NowRFC3339()),
	}
	if zoneID != "" {
		data[model.FieldZoneID] = jsonStr(zoneID)
	}
	if detail != "" {
		data[model.FieldDetail] = jsonStr(
			string([]rune(detail)[:min(len([]rune(detail)), maxDetail)]),
		)
	}
	result, err := records.Create(ctx, model.AlertNotifications, data, rc, nil)
	if err != nil {
		return uuid.Nil, fmt.Errorf("alert_notifications: %w", err)
	}
	return result.ID, nil
}
