// waf-bootstrap applies the WAAP personas (and an optional BOOTSTRAP_FILE overlay with initial
// users) to the one tenant waap runs under (model.SingleTenantID), or to BOOTSTRAP_TENANT_IDS when set. One-shot and safe to re-run: it only
// adds what is missing. Passwords come from the environment variable each user's secretRef
// names; with NODE_ENV=production a missing one aborts before anything is written.
package main

import (
	"os"

	"github.com/metap-org/metap/pkg/app"
	"github.com/metap-org/waap/model"

	_ "github.com/metap-org/waap/m-bootstrap"
	_ "github.com/metap-org/waap/m-management/alerting/entities"
	_ "github.com/metap-org/waap/m-management/billing/entities"
	_ "github.com/metap-org/waap/m-management/scanning/entities"
	_ "github.com/metap-org/waap/m-management/zones/entities"
)

func main() {
	if os.Getenv("BOOTSTRAP_TENANT_IDS") == "" {
		_ = os.Setenv("BOOTSTRAP_TENANT_IDS", model.SingleTenantID)
	}
	app.BootstrapMain(app.BootstrapOptions{Name: "waf-bootstrap"})
}
