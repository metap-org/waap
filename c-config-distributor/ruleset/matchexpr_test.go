package ruleset

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAnExpressionThePackageDidNotBuildIsNotPublished(t *testing.T) {
	_, err := json.Marshal(MatchExpr{Kind: "unknown"})
	assert.ErrorContains(t, err, "unknown MatchExpr kind")

	assert.Zero(t, ContentVersion(CompiledZone{
		Rules: []CompiledRule{{MatchExpr: MatchExpr{Kind: "unknown"}}},
	}))
}
