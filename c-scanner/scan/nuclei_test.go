package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeNuclei writes an executable that records its arguments and runs body.
func fakeNuclei(t *testing.T, body string) (binary, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	binary = filepath.Join(dir, "nuclei")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n" + body + "\n"
	require.NoError(t, os.WriteFile(binary, []byte(script), 0o755))
	return binary, argsFile
}

const output = `[INF] not a result
{"template-id":"git-config","host":"shop.example.com","matched-at":"https://shop.example.com/.git/config","info":{"name":"Git Config","description":" Exposed. ","severity":"medium"}}
{"template-id":"tech-detect","matcher-name":"nginx","host":"shop.example.com","info":{"name":"","severity":"info"}}
{"template-id":"odd","info":{"name":"Odd","severity":"unknown"}}
{"template-id":"cve-x","matched-at":"https://shop.example.com/x","info":{"name":"X","severity":"CRITICAL"}}`

func nucleiEngine(binary string) Nuclei {
	return Nuclei{
		Binary:    binary,
		Templates: "/templates",
		RateLimit: 50,
		PassKey:   "k",
		Resolver:  resolver{"shop.example.com": {"93.184.215.14"}},
	}
}

func collect(t *testing.T, engine Engine, j Job) ([]Finding, error) {
	var got []Finding
	err := engine.Scan(t.Context(), j, func(f Finding) error {
		got = append(got, f)
		return nil
	})
	return got, err
}

func TestNucleiResultsBecomeFindings(t *testing.T) {
	binary, argsFile := fakeNuclei(t, "cat <<'EOF'\n"+output+"\nEOF")
	got, err := collect(t, nucleiEngine(binary), job(jobID))
	require.NoError(t, err)
	require.Len(t, got, 4)

	assert.Equal(t, "git-config", got[0].Category)
	assert.Equal(t, "medium", got[0].Severity)
	assert.Equal(t, "https://shop.example.com/.git/config", got[0].Endpoint)
	assert.Equal(t, "Git Config\n\nExposed.", *got[0].Description)

	assert.Equal(t, "tech-detect:nginx", got[1].Category, "one finding per matcher")
	assert.Equal(t, "shop.example.com", got[1].Endpoint)
	assert.Nil(t, got[1].Description)

	assert.Equal(t, "info", got[2].Severity)
	assert.Equal(t, "shop.example.com", got[2].Endpoint, "the target when nuclei names nothing")
	assert.Equal(t, "critical", got[3].Severity)

	raw, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	assert.Subset(t, args, []string{
		"-u", "shop.example.com", "-t", "/templates",
		"-tags", "exposure,misconfig,tech,ssl",
		"-etags", "intrusive,dos,fuzz,bruteforce",
		"-rl", "50", "-duc", "-ni",
	})
	assert.Contains(t, string(raw), PassHeader+": v1.")
}

func TestTheScanTypeChoosesTheTemplates(t *testing.T) {
	n := Nuclei{RateLimit: 1}
	for scanType, tags := range map[string]string{
		FullScan: "exposure,misconfig,tech,ssl,cve",
		APIScan:  "api",
	} {
		j := job(jobID)
		j.ScanType = scanType
		args := n.args(t.Context(), j)
		assert.Contains(t, args, tags, scanType)
		assert.NotContains(t, args, "-H", "no key, no pass")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	n.PassKey = "k"
	assert.Contains(t, n.args(ctx, job(jobID)), "-H")
}

func TestNucleiFailures(t *testing.T) {
	// A private target is refused before nuclei runs.
	binary, argsFile := fakeNuclei(t, "")
	engine := nucleiEngine(binary)
	engine.Resolver = resolver{"shop.example.com": {"10.0.0.1"}}
	_, err := collect(t, engine, job(jobID))
	assert.ErrorIs(t, err, ErrTargetNotPublic)
	assert.NoFileExists(t, argsFile)
	engine.AllowPrivate = true
	_, err = collect(t, engine, job(jobID))
	assert.NoError(t, err, "unless allowed")

	// nuclei fails: its stderr says why.
	binary, _ = fakeNuclei(t, "echo 'no templates' >&2; exit 2")
	_, err = collect(t, nucleiEngine(binary), job(jobID))
	assert.ErrorContains(t, err, "no templates")

	// No nuclei at all.
	_, err = collect(t, nucleiEngine(filepath.Join(t.TempDir(), "missing")), job(jobID))
	assert.ErrorContains(t, err, "starting nuclei")

	// The results cannot be handed over: the scan stops.
	binary, _ = fakeNuclei(t, "cat <<'EOF'\n"+output+"\nEOF\nexec sleep 30")
	err = nucleiEngine(binary).Scan(t.Context(), job(jobID), func(Finding) error { return errBoom })
	assert.ErrorIs(t, err, errBoom)

	// Its time is up.
	binary, _ = fakeNuclei(t, "exec sleep 30")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err = nucleiEngine(binary).Scan(ctx, job(jobID), func(Finding) error { return nil })
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestStderrKeepsItsEnd(t *testing.T) {
	tl := &tail{limit: 4}
	_, _ = tl.Write([]byte("abc"))
	_, _ = tl.Write([]byte("def"))
	assert.Equal(t, "cdef", tl.String())
}
