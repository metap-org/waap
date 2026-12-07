package guard_test

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
)

// fixture is records holding one account, one zone in it, and its domain.
type fixture struct {
	records               *actiontest.Records
	who                   *permission.RequestContext
	account, zone, domain uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		who:     actiontest.Caller("admin"),
		account: uuid.New(),
		zone:    uuid.New(),
		domain:  uuid.New(),
	}
	f.setAccount(model.ChangeControlOff)
	f.records.Store(model.Zones, f.zone, map[string]any{
		"accountId":     f.account.String(),
		"hostname":      "www.example.com",
		"originAddress": "a",
		"domainId":      f.domain.String(),
	})
	f.records.Store(
		model.Domains,
		f.domain,
		map[string]any{"apexDomain": "example.com", "verificationToken": "tok"},
	)
	return f
}

func (f *fixture) setAccount(mode string) {
	f.records.Store(
		model.Accounts,
		f.account,
		map[string]any{"changeControl": mode, "slug": model.DefaultAccountSlug},
	)
}

func obj(pairs map[string]any) action.Object {
	out := action.Object{}
	for k, v := range pairs {
		out[k], _ = json.Marshal(v)
	}
	return out
}

func writeNothing(context.Context) error { return nil }
