package requestdata

import (
	"encoding/json"
	"testing"

	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/assert"
)

func TestAHistoryEntryLosesRequestData(t *testing.T) {
	incident := hiddenDiff(model.Incidents, json.RawMessage(
		`{"title":{"before":null,"after":"12 blocks from 203.0.113.7 in 15m"},"severity":{"after":"high"}}`,
	))
	assert.JSONEq(t,
		`{"title":{"before":null,"after":"12 blocks from … in 15m"},"severity":{"after":"high"}}`,
		string(incident))

	report := hiddenDiff(model.FalsePositives, json.RawMessage(
		`{"sourceIp":{"after":"203.0.113.7"},"requestPath":{"after":"/a"},`+
			`"reporterContact":{"after":"a@b.test"},"status":{"after":"new"}}`,
	))
	assert.JSONEq(t, `{"status":{"after":"new"}}`, string(report))

	assert.JSONEq(t, `{}`, string(hiddenDiff(model.Incidents, json.RawMessage(`[1]`))))
}
