// Layer: APP · guard. A decorator on metap's crud.RecordBackend, plugged in through app.Options.WrapBackend (see cmd/).

// Package guard is what the services of this domain share: the plan-limit Quota, change control
// (ChangeControl, Publishing), the ownership checks, and the Backend that routes each entity to the
// service that writes it (zone, rule, domain, account) and refuses a client's write to a change
// request. It is what app.Options.WrapBackend serves (the REST record routes, /api/{entity}) and
// what presets and change requests write through, so a person's edit, a preset and a published change get the same checks.
package guard

import (
	"github.com/metap-org/metap/pkg/crud"
)

// Backend is the guarded backend: a crud.RecordBackend whose calls for an entity another backend
// writes go to it (WithEntity), and whose change requests clients may not write.
type Backend struct {
	// RecordBackend is the assembled chain; every call goes through it.
	crud.RecordBackend

	base crud.RecordBackend
	// owned are the entities another backend writes (see WithEntity).
	owned map[string]crud.RecordBackend
}

// New guards inner.
func New(inner crud.RecordBackend) *Backend {
	b := &Backend{base: inner}
	b.RecordBackend = b.chain()
	return b
}

// WithEntity hands every call for entity to own, past the guard: for an entity whose rules are
// written as a service of its own (../zone, ../rule, ../domain, ../account).
func (b *Backend) WithEntity(entity string, own crud.RecordBackend) *Backend {
	if b.owned == nil {
		b.owned = map[string]crud.RecordBackend{}
	}
	b.owned[entity] = own
	b.RecordBackend = b.chain()
	return b
}

// chain is the one list of guards, innermost first.
func (b *Backend) chain() crud.RecordBackend {
	var c crud.RecordBackend = b.base
	c = &changeControlGuard{passthrough{c}}
	return crud.RouteBackends(c, b.owned)
}

var _ crud.RecordBackend = (*Backend)(nil)

// Base is the unguarded backend underneath the chain, for the caller that does its own bookkeeping.
func (b *Backend) Base() crud.RecordBackend { return b.base }
