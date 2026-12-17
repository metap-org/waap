// Layer: APP · guard. A decorator on metap's crud.RecordBackend, plugged in through app.Options.WrapBackend (see cmd/).

// Package guard is what the services of this domain share: the plan-limit Quota, change control
// (ChangeControl, Publishing), the ownership checks, and the Backend that routes each entity to the
// service that writes it (zone, rule, domain, account) and refuses a client's write to a change
// request. It is what app.Options.WrapBackend serves (the REST record routes, /api/{entity}) and
// what presets and change requests write through, so a person's edit, a preset and a published change get the same checks.
package guard

import (
	"github.com/metap-org/metap/pkg/action"
)

// Backend is the guarded backend: a crud.RecordBackend whose calls for an entity another backend
// writes go to it (WithEntity), and whose change requests clients may not write.
type Backend struct {
	// RecordBackend is the assembled chain; every call goes through it.
	action.Backend

	base action.Backend
	// owned are the entities another backend writes (see WithEntity).
	owned map[string]action.Backend
}

// New guards inner.
func New(inner action.Backend) *Backend {
	b := &Backend{base: inner}
	b.Backend = b.chain()
	return b
}

// WithEntity hands every call for entity to own, past the guard: for an entity whose rules are
// written as a service of its own (../zone, ../rule, ../domain, ../account).
func (b *Backend) WithEntity(entity string, own action.Backend) *Backend {
	if b.owned == nil {
		b.owned = map[string]action.Backend{}
	}
	b.owned[entity] = own
	b.Backend = b.chain()
	return b
}

// chain is the one list of guards, innermost first.
func (b *Backend) chain() action.Backend {
	var c action.Backend = b.base
	c = &changeControlGuard{c}
	// Outermost: whatever served the call, a zone goes out without its origin keys.
	return HideOriginKeys{action.RouteBackends(c, b.owned)}
}

var _ action.Backend = (*Backend)(nil)

// Base is the unguarded backend underneath the chain, for the caller that does its own bookkeeping.
func (b *Backend) Base() action.Backend { return b.base }
