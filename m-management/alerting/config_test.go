package alerting

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("ANALYTICS_URL", "http://analytics.test")
	cfg := LoadConfig()
	assert.Equal(t, "http://analytics.test", cfg.AnalyticsURL)
	events := cfg.events(nil)
	assert.Equal(t, model.SingleTenantID, events.Tokens.Tenant.String())
	assert.Equal(t, eventScanLimit, events.Limit)
}

func TestChannels(t *testing.T) {
	for raw, want := range map[string]struct {
		name      string
		delivered bool
	}{
		`{"webhook":"https://a.test"}`: {name: "webhook"},
		`{"email":"a@b.test"}`:         {name: "email", delivered: true},
		`{}`:                           {name: "none"},
		`{"webhook":7}`:                {name: "webhook"},
		`{"email":7}`:                  {name: "email"},
	} {
		assert.Equal(t, want.name, channelName(json.RawMessage(raw)), raw)
		if raw == `{"webhook":"https://a.test"}` {
			continue // the network is notify_test's
		}
		delivered, _ := Config{}.Deliver(context.Background(), json.RawMessage(raw), nil)
		assert.Equal(t, want.delivered, delivered, raw)
	}
}

func TestAWebhookThatAnswersAnErrorIsNotDelivered(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	delivered, detail := Config{
		AllowPrivateTargets: true,
	}.Deliver(
		context.Background(),
		json.RawMessage(`{"webhook":"`+server.URL+`"}`),
		nil,
	)
	assert.False(t, delivered)
	assert.Equal(t, "webhook 404", detail)
}

func TestAWindowThatIsNotANumber(t *testing.T) {
	_, ok := jsonAsInt(json.RawMessage(`"x"`))
	assert.False(t, ok)
}

func TestAWebhookNobodyAnswers(t *testing.T) {
	delivered, detail := Config{
		AllowPrivateTargets: true,
	}.Deliver(
		context.Background(),
		json.RawMessage(`{"webhook":"http://127.0.0.1:1/"}`),
		nil,
	)
	assert.False(t, delivered)
	assert.Equal(t, "webhook unreachable", detail)
}
