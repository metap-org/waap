// Layer: APP · routes. The action cdnPresets on waf.zones.

package cdn

import (
	"context"

	"github.com/metap-org/metap/pkg/permission"
	"github.com/metap-org/metap/pkg/web"
	"github.com/metap-org/waap/model"
)

// List is what the action answers.
type List struct {
	Presets []model.CDNPreset `json:"presets"`
}

// List is the action cdnPresets: every configured provider, for the portal's choice and for the
// control plane's compile. Ranges are public data, so reading zones is enough.
func (p Presets) List(context.Context, *permission.RequestContext) (List, error) {
	return List{Presets: p.All()}, nil
}

// Routes serves the actions. The check reads events through the record backend REST serves.
func Routes(presets Presets) web.Mount {
	return func(r *web.Router, state *web.State) {
		check := Checker{
			Records: state.RecordBackend(),
			Presets: presets,
		}
		authed := web.Authenticated(r, state)
		authed.Group(web.CanRunAction(state, model.Zones, model.ActionCDNPresets)).
			Post("/api/waf.zones/actions/cdnPresets", web.CollectionAction(presets.List))
		authed.Group(web.CanRunAction(state, model.Zones, model.ActionClientIPCheck)).
			Post("/api/waf.zones/{id}/actions/clientIpCheck", web.RecordAction(check.Check))
	}
}
