package pages

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/metap-org/waap/e-edge/clearance"
)

// browserStub gives the page's script the three things it uses, then prints the cookie it set.
const browserStub = `
const html = require("fs").readFileSync(process.argv[2], "utf8");
const attr = (name) => html.match(new RegExp(name + '="([^"]*)"'))[1];
globalThis.document = {
  cookie: "",
  getElementById: (id) => id === "challenge" ? { getAttribute: (n) => attr(n) } : {},
};
Object.defineProperty(globalThis, "navigator", { value: { cookieEnabled: true } });
globalThis.location = { reload: () => { console.log(document.cookie.split(";")[0]); process.exit(0); } };
eval(html.match(/<script>([\s\S]*)<\/script>/)[1]);
`

// The page's own SHA-256 and the edge's check must agree, so run the real script. Needs node.
func TestTheChallengeScriptSolvesWhatTheEdgeAccepts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "stub.js")
	require.NoError(t, os.WriteFile(stub, []byte(browserStub), 0o600))

	// Several clients: their puzzles differ in length, which exercises the SHA-256 padding.
	for _, ip := range []string{"1.2.3.4", "203.0.113.250", "2001:db8:85a3::8a2e:370:7334"} {
		w := httptest.NewRecorder()
		Challenge(w, clearance.NewPuzzle("secret", "zone-1", ip, 14), "waf_clearance_pow", RayID())
		assert.Equal(t, 503, w.Code)
		assert.Empty(t, w.Header().Get("Set-Cookie"), "the challenge itself hands out nothing")
		page := filepath.Join(dir, "page.html")
		require.NoError(t, os.WriteFile(page, w.Body.Bytes(), 0o600))

		cmd := exec.Command(node, stub, page)
		timer := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
		out, err := cmd.CombinedOutput()
		timer.Stop()
		require.NoError(t, err, string(out))
		assert.True(
			t,
			clearance.VerifySolution(
				strings.TrimSpace(string(out)),
				"waf_clearance",
				"secret",
				"zone-1",
				ip,
				14,
			),
			"%s: %s",
			ip,
			out,
		)
	}
}
