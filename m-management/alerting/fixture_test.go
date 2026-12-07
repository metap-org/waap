package alerting_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/permission/permissiontest"
	"github.com/metap-org/waap/m-management/alerting"
	"github.com/metap-org/waap/m-management/mocks/alertingmock"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/mock"
)

const any1 = mock.Anything

// fixture is the alerting service with the Analytics plane and the delivery mocked.
type fixture struct {
	alerting.Service
	records  *actiontest.Records
	sink     *actiontest.Sink
	policies *permissiontest.Store
	events   *alertingmock.Events
	sender   *alertingmock.Sender
	who      *permission.RequestContext
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{
		records:  &actiontest.Records{},
		policies: &permissiontest.Store{},
		who:      actiontest.Caller("admin"),
		events:   alertingmock.NewEvents(t),
		sender:   alertingmock.NewSender(t),
	}
	f.sink = &actiontest.Sink{Records: f.records}
	f.Service = alerting.Service{
		Records:     f.records,
		Sink:        f.sink,
		Events:      f.events,
		Sender:      f.sender,
		Permissions: permission.NewPermissionService(f.policies),
	}
	return f
}

// seen makes Analytics hold n events of one address on one zone.
func seen(n int, zone, ip string, at time.Time) []action.Record {
	data := action.Object{}
	for k, v := range map[string]string{"zoneId": zone, "sourceIp": ip, "occurredAt": at.UTC().Format(time.RFC3339)} {
		data[k], _ = json.Marshal(v)
	}
	out := make([]action.Record, n)
	for i := range out {
		out[i] = action.Record{
			ID:        uuid.New(),
			Data:      data,
			CreatedAt: at,
		}
	}
	return out
}

func (f *fixture) analyticsHas(events ...[]action.Record) {
	var all []action.Record
	for _, e := range events {
		all = append(all, e...)
	}
	f.events.EXPECT().Recent(any1, any1, any1, any1).Return(all, nil)
}

// policy is an enabled alert policy firing at threshold events.
func (f *fixture) policy(threshold int) uuid.UUID {
	id := uuid.New()
	f.records.Store(model.AlertPolicies, id, map[string]any{
		"name": "p", "enabled": true, "thresholdCount": threshold, "windowMinutes": 60,
		"channels": map[string]string{"email": "a@b.test"},
	})
	return id
}
