// Layer: APP · entity declaration. metap reads it to build the table, the REST routes, the permission checks and the workflow.

// waf.alert_notifications — audit log of 1 actual alert send, separate from AlertPolicy (config)
// since it's history, not configuration. See docs/02-domain-model.md. No workflow — append-only,
// written once when a send is attempted.
package entities

import (
	"github.com/metap-org/metap/pkg/metadata"
	"github.com/metap-org/metap/pkg/reconciler"
	"github.com/metap-org/waap/model"
)

func AlertNotificationEntity() metadata.EntityDefinition {
	return metadata.EntityDefinition{
		Name:      model.AlertNotifications,
		Label:     "Alert Notification",
		TableName: reconciler.TableNameFor(model.AlertNotifications),
		Fields: []metadata.EntityField{
			metadata.RefField(model.FieldAlertPolicyID, "Alert Policy", model.AlertPolicies, "name").
				Require().
				Index(),
			metadata.NewField(model.FieldTriggeredAt, "Triggered At", metadata.KindDatetime).
				Require().
				Index().
				Sort(),
			metadata.EnumField(model.FieldChannel, "Channel", "email", "webhook").Require(),
			metadata.EnumField(model.FieldDeliveryStatus, "Delivery Status", "sent", "failed").
				Require().
				Index(),
			// What happened in a short code ("webhook 500", "email could not be sent"), never the
			// transport's own error: a failed alert is the one an operator must be able to explain.
			metadata.NewField(model.FieldDetail, "Detail", metadata.KindString),
			// The zone the alert fired for (empty for a test alert): an alert for a zone is sent at
			// most once per policy window, which needs to know when that zone was last alerted.
			metadata.NewField(model.FieldZoneID, "Zone", metadata.KindString).Index(),
		},
		ListViews: []metadata.EntityListView{{
			Name:  "default",
			Label: "Default",
			Fields: []string{
				"alertPolicyId",
				model.FieldZoneID,
				"triggeredAt",
				"channel",
				"deliveryStatus",
				model.FieldDetail,
			},
			Filters:     []string{"alertPolicyId", model.FieldZoneID, "deliveryStatus"},
			DefaultSort: metadata.Ptr("-triggeredAt"),
			MaxLimit:    model.DefaultMaxListLimit,
		}},
		Audit: &metadata.EntityAuditConfig{Enabled: true},
	}
}

func init() { metadata.SubmitEntity(AlertNotificationEntity) }
