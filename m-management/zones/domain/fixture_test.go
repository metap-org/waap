package domain_test

import (
	"testing"

	"github.com/metap-org/waap/m-management/mocks/domainmock"
	"github.com/metap-org/waap/m-management/zones/domain"

	"github.com/google/uuid"
	"github.com/metap-org/metap/pkg/action/actiontest"
	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/waap/model"
	"github.com/stretchr/testify/mock"
)

const any1 = mock.Anything

// fixture is the domain service with one unproved domain and two zones under it.
type fixture struct {
	*domain.Service
	records *actiontest.Records
	sink    *actiontest.Sink
	guards  *domainmock.Guards
	net     *domainmock.Network
	who     *permission.RequestContext
	id      uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{
		records: &actiontest.Records{},
		sink:    &actiontest.Sink{},
		guards:  domainmock.NewGuards(t),
		net:     domainmock.NewNetwork(t),
		who:     actiontest.Caller("admin"),
		id:      uuid.New(),
	}
	f.Service = domain.NewService(domain.Deps{
		Records: f.records,
		Sink:    f.sink,
		Guards:  f.guards,
		Net:     f.net,
	})
	f.records.Store(
		model.Domains,
		f.id,
		map[string]any{"apexDomain": "example.com", "verificationToken": "tok"},
	)
	for range 2 {
		f.records.Store(model.Zones, uuid.New(), map[string]any{"domainId": f.id.String()})
	}
	return f
}
