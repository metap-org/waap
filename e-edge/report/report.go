// Package report lets a blocked visitor say "this should not have been blocked" (UC-61).
//
// The block page carries a form with a token the edge signed when it blocked the request: the
// zone, the visitor's address, the ray id and the (masked) path, with an expiry. Only the visitor
// who was blocked, from the same address and within the hour, can send a report for that block, so
// the form cannot be used to flood the SOC with reports about requests that never happened. The
// edge then posts the report to the control plane (never to management: the edge does not know it),
// which records it as a waf.false_positive_reports row.
package report

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
)

// TTL is how long after a block its report form works.
const TTL = time.Hour

// Limits on what a visitor may type.
const (
	MaxDescription = 2000
	MaxContact     = 200
)

// Claims is what a token says about the block it was issued for.
type Claims struct {
	ZoneID string `json:"z"`
	IP     string `json:"i"`
	Ray    string `json:"r"`
	Path   string `json:"p"`
	Expiry int64  `json:"e"`
}

// Issue signs a token for one block.
func Issue(secret string, c Claims) string {
	body, _ := json.Marshal(c) // plain strings and a number: cannot fail
	payload := base64.RawURLEncoding.EncodeToString(body)
	return payload + "." + sign(secret, payload)
}

// Verify returns the claims of a token issued by this fleet, for this address, not yet expired.
func Verify(secret, token, ip string, now time.Time) (Claims, bool) {
	payload, mac, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(sign(secret, payload))) {
		return Claims{}, false
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Claims{}, false
	}
	var c Claims
	if json.Unmarshal(body, &c) != nil || c.IP != ip || now.Unix() > c.Expiry {
		return Claims{}, false
	}
	return c, true
}

func sign(secret, payload string) string {
	h := hmac.New(sha256.New, []byte("report|"+secret))
	h.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Report is what the control plane receives (c-config-distributor/ingest, /ingest/reports).
type Report struct {
	ZoneID      string `json:"zoneId"`
	RayID       string `json:"rayId"`
	SourceIP    string `json:"sourceIp"`
	RequestPath string `json:"requestPath"`
	Description string `json:"description"`
	Contact     string `json:"contact,omitempty"`
}

// ErrInvalid: the visitor's input is not a report (empty or too long).
var ErrInvalid = errors.New("invalid report")

// New builds the report a visitor sent for the block in c.
func New(c Claims, description, contact string) (Report, error) {
	description, contact = strings.TrimSpace(description), strings.TrimSpace(contact)
	if description == "" || len(description) > MaxDescription || len(contact) > MaxContact {
		return Report{}, ErrInvalid
	}
	return Report{
		ZoneID:      c.ZoneID,
		RayID:       c.Ray,
		SourceIP:    c.IP,
		RequestPath: c.Path,
		Description: description,
		Contact:     contact,
	}, nil
}

// Sender posts reports to the control plane.
type Sender struct {
	URL    string
	Token  *string // the ingest token, as for events
	Client *http.Client
}

// Send posts one report and says whether the control plane took it.
func (s Sender) Send(ctx context.Context, r Report) error {
	body, _ := json.Marshal(r)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set(standard.HeaderContentType, standard.MediaTypeJSON)
	if s.Token != nil {
		req.Header.Set("x-waf-ingest-token", *s.Token)
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("control plane answered %d", resp.StatusCode)
	}
	return nil
}
