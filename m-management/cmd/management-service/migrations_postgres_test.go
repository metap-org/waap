//go:build integration

package main

import (
	"bytes"
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/metap-org/metap/pkg/app"
	"github.com/metap-org/metap/pkg/testkit"
	"github.com/stretchr/testify/require"
)

// The committed SQL, on a database that has only the platform's tables: it gives every entity what
// it needs (status checks each real table), comes off again, and applies a second time.
func TestTheCommittedMigrationsBuildAndRemoveTheSchema(t *testing.T) {
	pool := testkit.NewPostgres(t)
	u, err := url.Parse(testkit.BaseDatabaseURL())
	require.NoError(t, err)
	u.Path = "/" + pool.Config().ConnConfig.Database
	t.Setenv("DATABASE_URL", u.String())

	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var out bytes.Buffer
		err := app.MigrateCommand(ctx, options(), args, &out)
		return out.String(), err
	}
	_, err = run("status")
	require.ErrorIs(t, err, app.ErrSchemaNotReady)
	out, err := run("up")
	require.NoError(t, err, out)
	out, err = run("status")
	require.NoError(t, err, out)
	require.NotContains(t, out, "warning:", "the files leave nothing the entities do not ask for")

	// Every table is empty, so this needs no --allow-data-loss.
	out, err = run("down", "--to", "0", "--yes", "--include-first")
	require.NoError(t, err, out)
	var tables int
	require.NoError(
		t,
		pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_tables WHERE schemaname = 'waf'").
			Scan(&tables),
	)
	require.Zero(t, tables)
	out, err = run("up")
	require.NoError(t, err, out)
	out, err = run("status")
	require.NoError(t, err, out)
}

// 0015 (ADR-0057) on data shaped as before it: one domain for an apex that two accounts have zones
// under, and a domain with no zone. The oldest zone's account keeps the domain and its proof; the
// other account gets a domain of its own, unproved, and its zone moves to it; the orphan goes to
// the default account; every domain has its claim key.
func TestDomainsAreGivenToTheirAccounts(t *testing.T) {
	pool := testkit.NewPostgres(t)
	u, err := url.Parse(testkit.BaseDatabaseURL())
	require.NoError(t, err)
	u.Path = "/" + pool.Config().ConnConfig.Database
	t.Setenv("DATABASE_URL", u.String())
	ctx := context.Background()
	run := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		require.NoError(t, app.MigrateCommand(ctx, options(), args, &out), out.String())
	}
	run("up")
	run("down", "--to", "14", "--yes")

	var first, second string
	require.NoError(t, pool.QueryRow(
		ctx,
		`INSERT INTO waf_accounts (name, slug) VALUES ('First', 'first') RETURNING id::text`,
	).Scan(&first))
	require.NoError(t, pool.QueryRow(
		ctx,
		`INSERT INTO waf_accounts (name, slug) VALUES ('Second', 'second') RETURNING id::text`,
	).Scan(&second))
	var shared, orphan string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO waf_domains
		("apexDomain", "verificationToken", "verificationMethod", "verificationStatus")
		VALUES ('example.org', 'waf-verify-old', 'dnsTxt', 'verified') RETURNING id::text`).Scan(&shared))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO waf_domains
		("apexDomain", "verificationToken", "verificationMethod", "verificationStatus")
		VALUES ('lonely.org', 'waf-verify-lonely', 'dnsTxt', 'unverified') RETURNING id::text`).Scan(&orphan))
	zone := func(hostname, account string, age time.Duration) string {
		var id string
		require.NoError(t, pool.QueryRow(ctx, `INSERT INTO waf_zones
			(hostname, "accountId", "domainId", "verificationStatus", status, created_at)
			VALUES ($1, $2::uuid, $3::uuid, 'verified', 'active', now() - $4::interval) RETURNING id::text`,
			hostname, account, shared, age.String()).Scan(&id))
		return id
	}
	older := zone("a.example.org", first, 2*time.Hour)
	newer := zone("b.example.org", second, time.Hour)

	run("up")

	read := func(sql string, args ...any) []string {
		t.Helper()
		var a, b, c string
		require.NoError(t, pool.QueryRow(ctx, sql, args...).Scan(&a, &b, &c), sql)
		return []string{a, b, c}
	}
	require.Equal(
		t,
		[]string{first, first + "/example.org", "verified"},
		read(
			`SELECT "accountId"::text, "claimKey", "verificationStatus" FROM waf_domains WHERE id = $1::uuid`,
			shared,
		),
		"the oldest zone's account keeps the domain and its proof",
	)
	require.Equal(
		t,
		[]string{shared, "verified", first},
		read(
			`SELECT "domainId"::text, "verificationStatus", "accountId"::text FROM waf_zones WHERE id = $1::uuid`,
			older,
		),
	)
	got := read(`SELECT z."verificationStatus", d."accountId"::text, d."claimKey"
		FROM waf_zones z JOIN waf_domains d ON d.id = z."domainId" WHERE z.id = $1::uuid`, newer)
	require.Equal(t, []string{"unverified", second, second + "/example.org"}, got,
		"the other account proves the apex again, on a domain of its own")
	var token, status string
	require.NoError(t, pool.QueryRow(ctx, `SELECT d."verificationToken", d."verificationStatus"
		FROM waf_zones z JOIN waf_domains d ON d.id = z."domainId" WHERE z.id = $1::uuid`, newer).
		Scan(&token, &status))
	require.NotEqual(t, "waf-verify-old", token)
	require.Equal(t, "unverified", status)
	var orphanKey string
	require.NoError(t, pool.QueryRow(ctx, `SELECT d."claimKey" FROM waf_domains d
		JOIN waf_accounts a ON a.id = d."accountId" WHERE d.id = $1::uuid AND a.slug = 'default'`, orphan).
		Scan(&orphanKey))
	require.Contains(t, orphanKey, "/lonely.org", "the orphan goes to the default account")
}
