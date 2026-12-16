// Package pages renders what a blocked or challenged visitor actually sees.
//
// Deliberately plain: no external assets (a blocked visitor cannot be assumed to reach a CDN),
// no branding (per-zone branding is a v2 feature), and a ray id so a customer reporting "I got
// blocked" gives their operator something to search for.
package pages

import (
	_ "embed"
	"fmt"
	"net/http"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
)

// RayID is a short random token shown to the visitor and attached to the security event, so a
// support conversation can connect the two. Not a security control — it identifies a request,
// it does not authorise anything.
func RayID() string {
	// Time-based rather than a UUID dependency: uniqueness only has to hold well enough to find
	// one request in a log, and the edge's dependency list is kept deliberately short.
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func page(title, headline, detail, ray string) string {
	return pageWith(title, headline, detail, ray, "")
}

// pageWith is page with extra HTML (already safe) after the ray id.
func pageWith(title, headline, detail, ray, extra string) string {
	return fmt.Sprintf(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s</title>
<style>
  body { font: 15px/1.5 system-ui, sans-serif; background: #0b0d10; color: #e6e8eb;
         display: flex; min-height: 100vh; margin: 0; align-items: center; justify-content: center; }
  main { max-width: 34rem; padding: 2rem; }
  h1 { font-size: 1.35rem; margin: 0 0 .5rem; }
  p { color: #9aa3ad; margin: 0 0 1rem; }
  code { font-size: .8rem; color: #6f7883; }
  form { margin-top: 1.5rem; display: grid; gap: .5rem; }
  textarea, input { font: inherit; background: #15191e; color: #e6e8eb; border: 1px solid #2a3038;
                    border-radius: 6px; padding: .5rem; }
  button { font: inherit; padding: .5rem; border-radius: 6px; border: 0; background: #3b82f6;
           color: #fff; cursor: pointer; }
</style></head>
<body><main>
  <h1>%s</h1>
  <p>%s</p>
  <code>Ray ID: %s</code>%s
</main></body></html>`, title, headline, detail, ray, extra)
}

func writeHTML(w http.ResponseWriter, status int, body string) {
	w.Header().Set(standard.HeaderContentType, standard.MediaTypeHTML)
	// A blocked/challenge/error response must never be cached by anything in between — the rule
	// that produced it can be changed at any moment, and a cached response would outlive it.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// ReportPath is where the block page's form posts (package report). /__edge/ is the edge's own.
const ReportPath = "/__edge/report"

// Blocked renders the block page. With a report token, it carries a form to tell the site's
// security team the block was a mistake (UC-61); the token is base64url and a dot, safe in HTML.
func Blocked(w http.ResponseWriter, ray, reportToken string) {
	form := ""
	if reportToken != "" {
		form = fmt.Sprintf(`
  <form method="post" action="%s">
    <input type="hidden" name="token" value="%s">
    <textarea name="description" rows="3" maxlength="2000" required
      placeholder="What were you trying to do?"></textarea>
    <input name="contact" maxlength="200" placeholder="Email (optional, for a reply)">
    <button type="submit">Report a mistaken block</button>
  </form>`, ReportPath, reportToken)
	}
	html := pageWith("Request blocked", "This request was blocked",
		"The security rules for this site do not allow this request. If you believe this is a "+
			"mistake, tell the site's security team below, or contact the site owner and quote the "+
			"ray ID.", ray, form)
	writeHTML(w, http.StatusForbidden, html)
}

// ReportReceived answers a report that reached the security team.
func ReportReceived(w http.ResponseWriter, ray string) {
	writeHTML(w, http.StatusOK, page("Report sent", "Thank you",
		"The site's security team has your report and will look into it.", ray))
}

// ReportRefused answers a report the edge would not pass on: expired, not this visitor's, empty,
// too many, or the control plane did not take it.
func ReportRefused(w http.ResponseWriter, status int, why string) {
	writeHTML(w, status, page("Report not sent", "The report was not sent", why, "-"))
}

//go:embed challenge.js
var challengeScript string

// Challenge renders the challenge interstitial: a page whose script solves the puzzle (package
// clearance), puts the answer in solutionCookie and reloads. puzzle is server-made text of digits,
// dots and hex, and solutionCookie comes from this node's configuration.
//
// The page carries its own SHA-256 because the browser's (crypto.subtle) exists only on https.
// A reload does not resend a form: a POST that is challenged has to be sent again by its author.
func Challenge(w http.ResponseWriter, puzzle, solutionCookie, ray string) {
	html := fmt.Sprintf(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Checking your browser</title>
<style>
  body { font: 15px/1.5 system-ui, sans-serif; background: #0b0d10; color: #e6e8eb;
         display: flex; min-height: 100vh; margin: 0; align-items: center; justify-content: center; }
  main { max-width: 34rem; padding: 2rem; text-align: center; }
  h1 { font-size: 1.35rem; margin: 0 0 .5rem; }
  p { color: #9aa3ad; }
  code { font-size: .8rem; color: #6f7883; }
</style></head>
<body><main id="challenge" data-puzzle="%s" data-cookie="%s">
  <h1>Checking your browser&hellip;</h1>
  <p id="status">This takes a moment. The page reloads on its own.</p>
  <noscript><p>Turn JavaScript on to continue.</p></noscript>
  <code>Ray ID: %s</code>
</main>
<script>
%s</script></body></html>`, puzzle, solutionCookie, ray, challengeScript)
	w.Header().Set(standard.HeaderContentType, standard.MediaTypeHTML)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "2")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(html))
}

// UnknownHost renders the response for a Host this node has no rule-set for. Not a 404: the
// request never reached an origin, and saying "not found" would imply it did. 421 is the
// accurate answer — this server is not configured to serve that authority.
func UnknownHost(w http.ResponseWriter) {
	html := page("Not configured", "This hostname is not configured",
		"No protected zone matches the host in this request.", "-")
	writeHTML(w, http.StatusMisdirectedRequest, html)
}

// OriginUnreachable renders the response for when the origin could not be reached. Distinct
// from Blocked on purpose: a customer debugging their site needs to know whether the WAF stopped
// a request or their own server did not answer.
func OriginUnreachable(w http.ResponseWriter, ray string) {
	html := page("Origin unreachable", "The origin server did not respond",
		"The request passed this site's security rules, but the origin server could not be "+
			"reached.", ray)
	writeHTML(w, http.StatusBadGateway, html)
}

// PayloadTooLarge renders the response for a request body over the edge's limit. Distinct from
// Blocked and OriginUnreachable: the request never reached a rule or the origin.
func PayloadTooLarge(w http.ResponseWriter, ray string) {
	html := page("Request too large", "The request body is too large",
		"The request body exceeds the size this site accepts.", ray)
	writeHTML(w, http.StatusRequestEntityTooLarge, html)
}
