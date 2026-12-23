// Package management is the only place this worker talks to management-plane.
//
// Over management-plane's own REST API (/api/{entity}, metap's recordclient), not its database.
// That is a deliberate boundary choice: a direct Postgres read would couple this process to
// metap's dedicated-table layout and would bypass permission and validation entirely. Going
// through the API means this worker sees exactly what a portal user with its service account's
// role sees, and management-plane stays free to change how it stores things.
//
// Authentication is httpx.ServiceTokenSource — a real user this process logs in as, refreshed
// in the background. metap already learned the alternative the hard way: a hand-minted static
// JWT expired inside a running deployment and crashed the caller at boot.
//
// zonesURL is management-service, the one process that serves every entity. Telemetry does not go through here: it is written to the Analytics plane
// (package analytics).
package management

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/metap-org/metap/pkg/action"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/query"
	"github.com/metap-org/metap/pkg/recordclient"
	"github.com/metap-org/waap/model"
)

// global is the zoneId filter value of a rule or list that applies to every zone.
var global = ""

// Record is a record as reshaped from the REST response — the fixed envelope's id/status plus
// whichever data fields this package actually reads.
type Record struct {
	ID     string
	Status *string
	Data   map[string]json.RawMessage
	// Version is the record's lock version and All every field it has: what a config version's
	// snapshot of its sources holds, so a rollback can restore the record as it was.
	Version int32
	All     map[string]json.RawMessage
}

func (r Record) Str(field string) (string, bool) {
	raw, ok := r.Data[field]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func (r Record) Int64(field string) (int64, bool) {
	raw, ok := r.Data[field]
	if !ok {
		return 0, false
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return int64(n), true
}

func (r Record) Bool(field string) (bool, bool) {
	raw, ok := r.Data[field]
	if !ok {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, false
	}
	return b, true
}

// recordFrom keeps id/status and the fields this package reads, plus the tenant the records
// belong to as a synthetic "tenantId" entry: the REST record carries no tenant of its own, and
// every record this client reads is the logged-in tenant's, so the caller's tenant is the right
// answer. Without it a rule-set compiled by a resync had an empty tenantId while one compiled
// from an event had the real one.
func recordFrom(dto action.Record, fields []string, tenantID string) Record {
	data := make(map[string]json.RawMessage, len(fields)+1)
	for _, field := range fields {
		if v, ok := dto.Data[field]; ok {
			data[field] = v
		}
	}
	if tenantID != "" {
		data["tenantId"], _ = json.Marshal(tenantID)
	}
	return Record{
		ID:      dto.ID.String(),
		Status:  dto.Status,
		Data:    data,
		Version: dto.Version,
		All:     dto.Data,
	}
}

// tenantFromToken reads the tenantId claim of a JWT without verifying it: the token is the one this
// process just logged in with, so there is nothing to verify, only to read.
func tenantFromToken(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		TenantID string `json:"tenantId"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.TenantID
}

var (
	zoneFields = []string{
		model.FieldHostname,
		model.FieldOriginAddress,
		model.FieldProtectionMode,
		model.FieldConfigVersion,
		model.FieldUnderAttackUntil,
		// The origin lock (ADR-0051): readable by this process's role only.
		model.FieldOriginKeySlot,
		model.FieldOriginKeyA,
		model.FieldOriginKeyB,
		// Where the client's address comes from (ADR-0054).
		model.FieldClientIPSource,
		model.FieldCDNProvider,
		model.FieldClientIPHeader,
		model.FieldTrustedRanges,
		model.FieldCDNOnly,
		// A removed zone's own hostname, to take its rule-set down (ADR-0055).
		model.FieldRemovedHostname,
		// How the origin is reached and the zone's HTTPS settings (ADR-0056).
		model.FieldOriginProtocol,
		model.FieldOriginPort,
		model.FieldOriginHostHeader,
		model.FieldOriginTLSMode,
		model.FieldHSTSMaxAge,
		model.FieldHSTSIncludeSubdomains,
		model.FieldHSTSPreload,
		model.FieldHTTPSRedirect,
	}
	ddosFields = []string{
		model.FieldEnabled,
		model.FieldSensitivity,
		model.FieldAction,
		model.FieldRequestRateThreshold,
		model.FieldBurstWindow,
		model.FieldPathPrefix,
		model.FieldHTTPMethod,
		model.FieldPriority,
	}
	ruleFields = []string{
		model.FieldEnabled,
		model.FieldRuleType,
		model.FieldMatchCondition,
		model.FieldRateLimitThreshold,
		model.FieldRateLimitWindow,
		model.FieldName,
		model.FieldAction,
		model.FieldPriority,
		model.FieldExpiresAt,
		model.FieldRuleMode,
	}
	ipAccessListFields = []string{
		model.FieldEnabled,
		model.FieldType,
		model.FieldValue,
		model.FieldExpiresAt,
	}
)

type Client struct {
	records *recordclient.Client
	token   *httpx.ServiceTokenSource
}

// New is a Client for the service at zonesURL; token signs every call.
func New(zonesURL string, token *httpx.ServiceTokenSource) *Client {
	return &Client{
		records: recordclient.New(zonesURL, token),
		token:   token,
	}
}

// list reads every page. A partial answer is worse than none: the resync takes a zone it was not
// told about off the edge, and a rule left out stops being enforced.
func (d *Client) list(
	ctx context.Context,
	entity string,
	fields []string,
	zoneID *string,
	limit int64,
) ([]Record, error) {
	input := query.ListInput{Limit: limit}
	if zoneID != nil {
		input.Filters = [][2]string{{model.FieldZoneID, *zoneID}}
	}
	var records []Record
	for {
		res, err := d.records.List(ctx, entity, input, nil)
		if se, ok := action.AsError(err); ok && se.Status == http.StatusNotFound {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("listing %s: %w", entity, err)
		}
		for _, r := range res.Data {
			records = append(records, recordFrom(r, fields, tenantFromToken(d.token.Current())))
		}
		if res.Page.NextCursor == nil || *res.Page.NextCursor == "" {
			return records, nil
		}
		input.Cursor = res.Page.NextCursor
	}
}

func (d *Client) get(
	ctx context.Context,
	entity string,
	fields []string,
	id string,
) (*Record, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return nil, nil
	}
	res, err := d.records.Get(ctx, entity, parsed, nil)
	if se, ok := action.AsError(err); ok && se.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", entity, id, err)
	}
	record := recordFrom(res.Record, fields, tenantFromToken(d.token.Current()))
	return &record, nil
}

func (d *Client) Zone(ctx context.Context, zoneID string) (*Record, error) {
	return d.get(ctx, model.Zones, zoneFields, zoneID)
}

// AllZones fetches every zone, however many pages that takes.
func (d *Client) AllZones(ctx context.Context) ([]Record, error) {
	return d.list(ctx, model.Zones, zoneFields, nil, 50)
}

// DdosPoliciesFor returns every DDoS policy on this zone — a zone can carry more than one,
// scoped by path/method.
func (d *Client) DdosPoliciesFor(ctx context.Context, zoneID string) ([]Record, error) {
	return d.list(ctx, model.DdosPolicies, ddosFields, &zoneID, 50)
}

func (d *Client) RulesFor(ctx context.Context, zoneID string) ([]Record, error) {
	return d.list(ctx, model.FirewallRules, ruleFields, &zoneID, 50)
}

// GlobalRulesFor returns global ("global") FirewallRules — zoneId unset applies to
// every zone. zoneId: "" (empty value) is metap-query's own "field is unset" convention.
func (d *Client) GlobalRulesFor(ctx context.Context) ([]Record, error) {
	return d.list(ctx, model.FirewallRules, ruleFields, &global, 50)
}

func (d *Client) IPAccessListsFor(ctx context.Context, zoneID string) ([]Record, error) {
	return d.list(ctx, model.IPAccessLists, ipAccessListFields, &zoneID, 100)
}

// GlobalIPAccessListsFor returns global ("global") IpAccessList entries — same
// zoneId: "" (empty) convention as GlobalRulesFor.
func (d *Client) GlobalIPAccessListsFor(ctx context.Context) ([]Record, error) {
	return d.list(ctx, model.IPAccessLists, ipAccessListFields, &global, 100)
}

// FalsePositive is a blocked visitor's report, as the edge passed it on.
type FalsePositive struct {
	ZoneID      string `json:"zoneId"`
	RayID       string `json:"rayId"`
	SourceIP    string `json:"sourceIp"`
	RequestPath string `json:"requestPath"`
	Description string `json:"description"`
	Contact     string `json:"contact,omitempty"`
}

// RecordFalsePositive opens a waf.false_positive_reports row for the SOC (UC-61, UC-62), as this
// process's service user (it needs create on that entity: role control_plane).
func (d *Client) RecordFalsePositive(ctx context.Context, report FalsePositive) error {
	data := action.Object{}
	for field, value := range map[string]string{
		model.FieldZoneID:          report.ZoneID,
		model.FieldRequestID:       report.RayID,
		model.FieldSourceIP:        report.SourceIP,
		model.FieldRequestPath:     report.RequestPath,
		model.FieldDescription:     report.Description,
		model.FieldReporterContact: report.Contact,
	} {
		if value != "" {
			data[field], _ = json.Marshal(value)
		}
	}
	if _, err := d.records.Create(ctx, model.FalsePositives, data, nil, nil); err != nil {
		return fmt.Errorf("recording a false positive report: %w", err)
	}
	return nil
}

// PublishedVersion is what the control plane published for one zone (waf.config_versions).
type PublishedVersion struct {
	ZoneID         string
	ContentVersion int64
	Sources        any
	Compiled       any
}

// RecordVersion records a published version. Management numbers it, and records nothing when the
// content is the zone's newest version already (zones/configversion).
func (d *Client) RecordVersion(ctx context.Context, v PublishedVersion) error {
	data := action.Object{}
	for field, value := range map[string]any{
		model.FieldZoneID:         v.ZoneID,
		model.FieldContentVersion: v.ContentVersion,
		model.FieldSources:        v.Sources,
		model.FieldCompiled:       v.Compiled,
	} {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		data[field] = raw
	}
	if _, err := d.records.Create(ctx, model.ConfigVersions, data, nil, nil); err != nil {
		return fmt.Errorf("recording config version of zone %s: %w", v.ZoneID, err)
	}
	return nil
}

// MarkRolledOut writes, once, that every live edge node runs the zone's newest version with this
// content (UC-47): when, and on how many nodes. It answers false when management has no such
// version yet, true when the version is marked, by this call or before it.
func (d *Client) MarkRolledOut(
	ctx context.Context,
	zoneID string,
	contentVersion int64,
	nodes int,
	at time.Time,
) (bool, error) {
	newest := "-" + model.FieldVersion
	res, err := d.records.List(ctx, model.ConfigVersions, query.ListInput{
		Limit: 1,
		Sort:  &newest,
		Filters: [][2]string{
			{model.FieldZoneID, zoneID},
			{model.FieldContentVersion, strconv.FormatInt(contentVersion, 10)},
		},
	}, nil)
	if err != nil {
		return false, fmt.Errorf("finding the config version of zone %s: %w", zoneID, err)
	}
	if len(res.Data) == 0 {
		return false, nil
	}
	version := res.Data[0]
	if raw, ok := version.Data[model.FieldRolledOutAt]; ok && string(raw) != "null" {
		return true, nil
	}
	data := action.Object{}
	data[model.FieldRolledOutAt], _ = json.Marshal(at.UTC().Format(time.RFC3339))
	data[model.FieldNodes], _ = json.Marshal(nodes)
	if _, err := d.records.Update(ctx, model.ConfigVersions, version.ID, version.Version, data,
		nil, nil); err != nil {
		return false, fmt.Errorf("marking config version %s rolled out: %w", version.ID, err)
	}
	return true, nil
}

// CDNPresets are the CDN providers' headers and ranges management is configured with (ADR-0054),
// by name.
func (d *Client) CDNPresets(ctx context.Context) (map[string]model.CDNPreset, error) {
	out, err := d.records.Invoke(ctx, action.Call{
		Entity: model.Zones,
		Name:   model.ActionCDNPresets,
	})
	if err != nil {
		return nil, fmt.Errorf("cdn presets: %w", err)
	}
	var list []model.CDNPreset
	if err := json.Unmarshal(out["presets"], &list); err != nil {
		return nil, fmt.Errorf("cdn presets: %w", err)
	}
	byName := make(map[string]model.CDNPreset, len(list))
	for _, p := range list {
		byName[p.Name] = p
	}
	return byName, nil
}
