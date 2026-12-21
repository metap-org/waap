package alerting

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/auth/mail"
	"github.com/stretchr/testify/assert"

	"github.com/metap-org/waap/model"
)

func TestTheEmailChannelSendsAndSaysWhatHappened(t *testing.T) {
	var sent string
	var fail error
	mailer := mail.New(mail.Config{Host: "smtp.test", From: "waap@example.test"}).WithSender(
		func(_ context.Context, _ mail.Config, _ string, msg []byte) error {
			sent = string(msg)
			return fail
		})
	deliver := func(c Config, address string) (bool, string) {
		channels, _ := json.Marshal(map[string]string{"email": address})
		return c.Deliver(context.Background(), channels,
			map[string]any{"policy": "Spike", "zone": "shop.test", "eventCount": 12})
	}
	cfg := Config{Mail: mailer}

	ok, detail := deliver(cfg, "soc@example.test")
	assert.True(t, ok, detail)
	assert.Contains(t, sent, "Subject: WAAP alert: Spike\r\n")
	assert.Contains(t, sent, "eventCount: 12\r\npolicy: Spike\r\nzone: shop.test\r\n")

	ok, detail = deliver(cfg, "a@example.test, b@example.test")
	assert.False(t, ok)
	assert.Equal(t, "email refused: not a single email address", detail)

	fail = errors.New("dial tcp 10.0.0.1:25: refused")
	ok, detail = deliver(cfg, "soc@example.test")
	assert.False(t, ok)
	assert.Equal(t, "email could not be sent", detail, "the transport error stays in the log")

	for _, c := range []Config{{}, {Mail: mail.New(mail.Config{})}} {
		ok, detail = deliver(c, "soc@example.test")
		assert.False(t, ok)
		assert.Equal(t, "email is not configured on this server", detail)
	}
}

func TestAnAlertNamesItsZoneWhenItCanBeRead(t *testing.T) {
	records := &actiontest.Records{}
	id := uuid.New()
	records.Store(model.Zones, id, map[string]any{model.FieldHostname: "shop.test"})
	s, who := Service{Records: records}, actiontest.Caller("admin")
	assert.Equal(t, "shop.test", s.hostname(context.Background(), who, id.String()))
	assert.Empty(t, s.hostname(context.Background(), who, uuid.NewString()))
	assert.Empty(t, s.hostname(context.Background(), who, ""))
}

func TestAnEmailGoesOnlyToTheAllowedDomains(t *testing.T) {
	assert.Equal(t, []string{"a.test", "b.test"}, domains(" A.test, ,b.test "))
	assert.Empty(t, domains(""))

	sent := 0
	mailer := mail.New(mail.Config{Host: "smtp.test", From: "waap@example.test"}).WithSender(
		func(context.Context, mail.Config, string, []byte) error { sent++; return nil })
	cfg := Config{Mail: mailer, EmailDomains: []string{"example.test"}}
	for to, want := range map[string]bool{
		"soc@example.test":   true,
		"SOC@Example.TEST":   true,
		"x@evil.test":        false,
		"x@sub.example.test": false,
		"example.test":       false,
	} {
		ok, detail := cfg.mail(context.Background(), to, map[string]any{})
		assert.Equal(t, want, ok, to+": "+detail)
	}
}
