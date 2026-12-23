-- Written by hand (ADR-0057, decision 6): give every existing domain to one account, and every
-- other account with zones under it a domain of its own, unproved. It must not change once it has
-- been applied anywhere. Runs in one transaction.

-- 1. A domain goes to the account of its oldest zone that is not deleted (that account's zones
--    keep their proof and token).
WITH owner AS (
    SELECT DISTINCT ON (z."domainId") z."domainId" AS domain_id, z."accountId" AS account_id
    FROM "waf_zones" z
    WHERE z."domainId" IS NOT NULL AND z."accountId" IS NOT NULL AND z.deleted = false
    ORDER BY z."domainId", z.created_at, z.id
)
UPDATE "waf_domains" d
SET "accountId" = owner.account_id
FROM owner
WHERE d.id = owner.domain_id AND d."accountId" IS NULL;

-- 2. A domain with no live zone goes to the default account, made if there is none.
INSERT INTO "waf_accounts" (name, slug)
SELECT 'Default', 'default'
WHERE EXISTS (SELECT 1 FROM "waf_domains" WHERE "accountId" IS NULL)
  AND NOT EXISTS (SELECT 1 FROM "waf_accounts" WHERE slug = 'default' AND deleted = false);

UPDATE "waf_domains"
SET "accountId" = (
    SELECT id FROM "waf_accounts" WHERE slug = 'default' AND deleted = false
    ORDER BY created_at, id LIMIT 1
)
WHERE "accountId" IS NULL;

-- 3. Every other account with live zones under a domain gets its own domain for that apex:
--    unverified, with a new token of the server's format.
INSERT INTO "waf_domains"
    ("apexDomain", "accountId", "verificationToken", "verificationMethod", "verificationStatus")
SELECT DISTINCT d."apexDomain", z."accountId",
       'waf-verify-' || gen_random_uuid()::text, 'dnsTxt', 'unverified'
FROM "waf_zones" z
JOIN "waf_domains" d ON d.id = z."domainId"
WHERE z.deleted = false AND z."accountId" IS NOT NULL AND z."accountId" <> d."accountId";

-- 4. Their zones move to it and are no longer verified (a zone that is running keeps running: the
--    proof is checked when a zone is activated).
UPDATE "waf_zones" z
SET "domainId" = mine.id, "verificationStatus" = 'unverified', version = z.version + 1, updated_at = now()
FROM "waf_domains" old, "waf_domains" mine
WHERE old.id = z."domainId"
  AND z.deleted = false
  AND z."accountId" <> old."accountId"
  AND mine."accountId" = z."accountId"
  AND mine."apexDomain" = old."apexDomain"
  AND mine.deleted = false;

-- 5. The unique key of every domain: its account and apex.
UPDATE "waf_domains"
SET "claimKey" = "accountId"::text || '/' || "apexDomain"
WHERE "claimKey" IS NULL;
