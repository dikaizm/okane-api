package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ---- config (settings table, key 'config') ----

type DiscoveryConfig struct {
	Enabled         bool     `json:"enabled"`
	FrequencyHours  int      `json:"frequency_hours"`
	Categories      []string `json:"categories"`
	Languages       []string `json:"languages"`
	Years           []int    `json:"years"`
	Keywords        []string `json:"keywords"` // industry/country terms appended to queries, e.g. "Tbk", "bank"
	MaxQueries      int      `json:"max_queries"`
	ResultsPerQuery int      `json:"results_per_query"`
}

type Config struct {
	Weights  map[string]float64 `json:"weights"`
	Priority struct {
		High   int `json:"high"`
		Medium int `json:"medium"`
	} `json:"priority"`
	Discovery DiscoveryConfig `json:"discovery"`
	Websites  struct {
		ReauditDays int `json:"reaudit_days"`
	} `json:"websites"`
	Targets struct { // used by agents and the explorer defaults
		Industries   []string `json:"industries"`
		Countries    []string `json:"countries"`
		CompanySizes []string `json:"company_sizes"`
		Services     []string `json:"services"`
	} `json:"targets"`
	MinLeadScore int `json:"min_lead_score"`
}

var dimensionKeys = []string{"service_relevance", "demand_signal", "commercial_potential", "timing", "contact_accessibility", "evidence_confidence"}

var serviceCategories = []string{"publication_redesign", "annual_report_layout", "sustainability_report_design",
	"company_profile_design", "book_editorial_layout", "infographic_dataviz", "website_redesign", "uiux_improvement",
	"dashboard_development", "web_app_development", "corporate_website_development"}

func defaultConfig() Config {
	var c Config
	c.Weights = map[string]float64{"service_relevance": 25, "demand_signal": 25, "commercial_potential": 20,
		"timing": 15, "contact_accessibility": 10, "evidence_confidence": 5}
	c.Priority.High, c.Priority.Medium = 70, 45
	c.Discovery = DiscoveryConfig{FrequencyHours: 24, Categories: []string{"annual_report", "sustainability_report", "company_profile"},
		Languages: []string{"en", "id"}, Years: []int{2025, 2026}, MaxQueries: 20, ResultsPerQuery: 20}
	c.Websites.ReauditDays = 30
	return c
}

func getConfig(ctx context.Context) (Config, error) {
	c := defaultConfig()
	var raw []byte
	err := db.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'config'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	return c, err
}

func getSettings(w http.ResponseWriter, r *http.Request) {
	c, err := getConfig(r.Context())
	respond(w, map[string]any{"config": c, "dimensions": dimensionKeys, "service_categories": serviceCategories,
		"publication_categories": keys(categoryPhrases), "brave_configured": braveConfigured()}, err)
}

// putSettings replaces the config (admin only) and re-scores every opportunity with the new weights.
func putSettings(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	c := defaultConfig()
	if !decode(w, r, &c) {
		return
	}
	total := 0.0
	for _, k := range dimensionKeys {
		if c.Weights[k] < 0 {
			fail(w, 400, "weights must be >= 0")
			return
		}
		total += c.Weights[k]
	}
	if total == 0 || c.Priority.High <= c.Priority.Medium || c.Discovery.FrequencyHours < 1 {
		fail(w, 400, "weights must sum > 0, priority.high > priority.medium, frequency_hours >= 1")
		return
	}
	raw, _ := json.Marshal(c)
	ctx := r.Context()
	if _, err := db.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('config', $1)
		ON CONFLICT (key) DO UPDATE SET value = $1, updated_at = now()`, raw); err != nil {
		respond(w, nil, err)
		return
	}
	n, err := rescoreAll(ctx, c)
	respond(w, map[string]any{"config": c, "rescored": n}, err)
}

// ponytail: rescores row by row; fine to ~100k opportunities, then do it in SQL.
func rescoreAll(ctx context.Context, c Config) (int, error) {
	rows, _ := db.Query(ctx, `SELECT id, dimensions FROM opportunities`)
	type row struct {
		ID         int64
		Dimensions map[string]float64
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return 0, err
	}
	for _, o := range list {
		s, p := computeScore(o.Dimensions, c)
		if _, err := db.Exec(ctx, `UPDATE opportunities SET score = $2, priority = $3 WHERE id = $1`, o.ID, s, p); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// computeScore = weighted mean of 0–100 dimension scores → (0–100, priority).
func computeScore(dims map[string]float64, c Config) (int, string) {
	sum, total := 0.0, 0.0
	for _, k := range dimensionKeys {
		sum += c.Weights[k] * dims[k]
		total += c.Weights[k]
	}
	score := 0
	if total > 0 {
		score = int(math.Round(sum / total))
	}
	switch {
	case score >= c.Priority.High:
		return score, "high"
	case score >= c.Priority.Medium:
		return score, "medium"
	}
	return score, "low"
}

// ---- signals ----

func listSignals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("s.kind = $?", q.Get("kind"))
	f.add("s.type = $?", q.Get("type"))
	f.add("s.company_id = $?::bigint", q.Get("company_id"))
	f.add("(s.title ILIKE '%' || $? || '%' OR s.evidence ILIKE '%' || $? || '%' OR c.name ILIKE '%' || $? || '%')", q.Get("q"))
	listJSON(w, r, `SELECT s.*, c.name AS company_name FROM signals s JOIN companies c ON c.id = s.company_id`, f,
		"ORDER BY s.discovered_at DESC LIMIT 300")
}

// createSignal is the ingest point for demand discovery. Evidence + source URL are mandatory (spec §5.3, §14.3).
func createSignal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID  int64    `json:"company_id"`
		Kind       string   `json:"kind"` // direct | indirect
		Type       string   `json:"type"`
		Title      string   `json:"title"`
		Evidence   string   `json:"evidence"`
		SourceURL  string   `json:"source_url"`
		SignalDate *string  `json:"signal_date"` // YYYY-MM-DD
		Confidence *float32 `json:"confidence"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !isHTTPURL(in.SourceURL) {
		fail(w, 400, "source_url must be an http(s) URL")
		return
	}
	if in.CompanyID == 0 || in.Type == "" || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Evidence) == "" {
		fail(w, 400, "company_id, type, title, evidence required")
		return
	}
	out, err := oneJSON(r.Context(), `INSERT INTO signals (company_id, kind, type, title, evidence, source_url, signal_date, confidence, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING *`,
		in.CompanyID, in.Kind, in.Type, in.Title, in.Evidence, in.SourceURL, in.SignalDate, in.Confidence, actor(r))
	created(w, out, err)
}

// createFact records one enrichment data point with provenance (spec §6).
func createFact(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key        string   `json:"key"`
		Value      string   `json:"value"`
		Verified   bool     `json:"verified"`
		Confidence *float32 `json:"confidence"`
		SourceURL  string   `json:"source_url"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Key == "" || in.Value == "" || !isHTTPURL(in.SourceURL) {
		fail(w, 400, "key, value and http(s) source_url required — never record unsourced estimates")
		return
	}
	out, err := oneJSON(r.Context(), `INSERT INTO company_facts (company_id, key, value, verified, confidence, source_url)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING *`, pathID(r), in.Key, in.Value, in.Verified, in.Confidence, in.SourceURL)
	created(w, out, err)
}

// ---- opportunities ----

type Assessment struct {
	Need                string     `json:"need"`
	RecommendedService  string     `json:"recommended_service"`
	Facts               []string   `json:"facts"`      // observed, verifiable
	Inferences          []string   `json:"inferences"` // AI reasoning, explicitly not facts
	Evidence            []Evidence `json:"evidence"`
	DecisionMaker       string     `json:"decision_maker"`
	Approach            string     `json:"approach"`
	Risks               []string   `json:"risks"`
	CommercialPotential string     `json:"commercial_potential"`
	Timing              string     `json:"timing"`
	Confidence          string     `json:"confidence"` // low | medium | high
}

type Evidence struct {
	SourceURL string `json:"source_url"`
	Note      string `json:"note"`
}

const opportunitySelect = `SELECT o.*, c.name AS company_name, NOT EXISTS (SELECT 1 FROM opportunities n
	WHERE n.company_id = o.company_id AND n.service_category = o.service_category AND n.created_at > o.created_at) AS current
	FROM opportunities o JOIN companies c ON c.id = o.company_id`

func listOpportunities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("o.review_status = $?", q.Get("review_status"))
	f.add("o.service_category = $?", q.Get("category"))
	f.add("o.priority = $?", q.Get("priority"))
	f.add("o.company_id = $?::bigint", q.Get("company_id"))
	f.add("o.score >= $?::int", q.Get("min_score"))
	sql := opportunitySelect
	if q.Get("all") != "1" { // default: only the latest assessment per company+category
		sql = `SELECT * FROM (` + opportunitySelect + `) o`
		f.where = append(f.where, "o.current")
	}
	listJSON(w, r, sql, f, "ORDER BY o.score DESC, o.created_at DESC LIMIT 300")
}

// createOpportunity records an assessment. The server computes score/priority from dimension scores
// and the configured weights, so agents can't bypass the scoring model.
func createOpportunity(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID       int64              `json:"company_id"`
		ServiceCategory string             `json:"service_category"`
		Dimensions      map[string]float64 `json:"dimensions"`
		Assessment      Assessment         `json:"assessment"`
	}
	if !decode(w, r, &in) {
		return
	}
	if msg := validateOpportunity(in.ServiceCategory, in.Dimensions, in.Assessment); msg != "" {
		fail(w, 400, msg)
		return
	}
	cfg, err := getConfig(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	score, priority := computeScore(in.Dimensions, cfg)
	dims, _ := json.Marshal(in.Dimensions)
	asmt, _ := json.Marshal(in.Assessment)
	out, err := oneJSON(r.Context(), `INSERT INTO opportunities (company_id, service_category, score, priority, dimensions, assessment, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *`,
		in.CompanyID, in.ServiceCategory, score, priority, dims, asmt, actor(r))
	created(w, out, err)
}

func validateOpportunity(cat string, dims map[string]float64, a Assessment) string {
	if !slices.Contains(serviceCategories, cat) {
		return "service_category must be one of: " + strings.Join(serviceCategories, ", ")
	}
	if msg := validateDims(dims); msg != "" {
		return msg
	}
	if strings.TrimSpace(a.Need) == "" || len(a.Facts) == 0 {
		return "assessment.need and at least one observed fact (assessment.facts) required"
	}
	if len(a.Evidence) == 0 {
		return "assessment.evidence needs at least one {source_url, note} — every opportunity must be evidence-backed"
	}
	for _, e := range a.Evidence {
		if !isHTTPURL(e.SourceURL) {
			return fmt.Sprintf("evidence source_url %q is not an http(s) URL", e.SourceURL)
		}
	}
	return ""
}

// reviewOpportunity = human accept/reject, optionally correcting dimension scores (admin only).
func reviewOpportunity(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	var in struct {
		ReviewStatus string             `json:"review_status"`
		Dimensions   map[string]float64 `json:"dimensions"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Dimensions != nil {
		if msg := validateDims(in.Dimensions); msg != "" {
			fail(w, 400, msg)
			return
		}
		cfg, err := getConfig(ctx)
		if err != nil {
			respond(w, nil, err)
			return
		}
		s, p := computeScore(in.Dimensions, cfg)
		dims, _ := json.Marshal(in.Dimensions)
		if _, err := db.Exec(ctx, `UPDATE opportunities SET dimensions = $2, score = $3, priority = $4 WHERE id = $1`, pathID(r), dims, s, p); err != nil {
			respond(w, nil, err)
			return
		}
	}
	if in.ReviewStatus != "" {
		if _, err := db.Exec(ctx, `UPDATE opportunities SET review_status = $2 WHERE id = $1`, pathID(r), in.ReviewStatus); err != nil {
			respond(w, nil, err)
			return
		}
		if in.ReviewStatus == "accepted" { // accepted opportunity ⇒ company is qualified (never moves backwards)
			db.Exec(ctx, `UPDATE companies SET status = 'qualified', updated_at = now()
				WHERE id = (SELECT company_id FROM opportunities WHERE id = $1) AND status IN ('discovered','researching')`, pathID(r))
		}
	}
	out, err := oneJSON(ctx, opportunitySelect+" WHERE o.id = $1", pathID(r))
	respond(w, out, err)
}

// ---- contacts ----

func listContacts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("ct.company_id = $?::bigint", q.Get("company_id"))
	f.add("(ct.name ILIKE '%' || $? || '%' OR ct.role ILIKE '%' || $? || '%' OR c.name ILIKE '%' || $? || '%')", q.Get("q"))
	listJSON(w, r, `SELECT ct.*, c.name AS company_name FROM contacts ct JOIN companies c ON c.id = ct.company_id`, f,
		"ORDER BY ct.created_at DESC LIMIT 300")
}

func createContact(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID int64  `json:"company_id"`
		Name      string `json:"name"`
		Role      string `json:"role"`
		Email     string `json:"email"`
		LinkedIn  string `json:"linkedin"`
		Verified  bool   `json:"verified"`
		SourceURL string `json:"source_url"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !isHTTPURL(in.SourceURL) {
		fail(w, 400, "source_url (where this contact is publicly listed) required")
		return
	}
	if in.Email != "" {
		if _, err := mail.ParseAddress(in.Email); err != nil {
			fail(w, 400, "invalid email")
			return
		}
	}
	if in.Name == "" && in.Email == "" && in.Role == "" {
		fail(w, 400, "name, role or email required")
		return
	}
	out, err := oneJSON(r.Context(), `INSERT INTO contacts (company_id, name, role, email, linkedin, verified, source_url, created_by)
		VALUES ($1, NULLIF($2,''), NULLIF($3,''), NULLIF($4,''), NULLIF($5,''), $6, $7, $8) RETURNING *`,
		in.CompanyID, in.Name, in.Role, in.Email, in.LinkedIn, in.Verified, in.SourceURL, actor(r))
	created(w, out, err)
}

// ---- outreach: drafts only; sending happens outside the system and is recorded by a human ----

const outreachSelect = `SELECT ou.*, c.name AS company_name, ct.name AS contact_name, ct.email AS contact_email, ct.role AS contact_role
	FROM outreach ou JOIN companies c ON c.id = ou.company_id LEFT JOIN contacts ct ON ct.id = ou.contact_id`

func listOutreach(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("ou.status = $?", q.Get("status"))
	f.add("ou.company_id = $?::bigint", q.Get("company_id"))
	if q.Get("due") == "1" {
		f.where = append(f.where, "ou.follow_up_at <= current_date AND ou.status IN ('sent','approved')")
	}
	listJSON(w, r, outreachSelect, f, "ORDER BY ou.updated_at DESC LIMIT 300")
}

func createOutreach(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID  int64   `json:"company_id"`
		ContactID  *int64  `json:"contact_id"`
		Subject    string  `json:"subject"`
		Body       string  `json:"body"`
		FollowUpAt *string `json:"follow_up_at"`
		Notes      string  `json:"notes"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Subject) == "" || strings.TrimSpace(in.Body) == "" {
		fail(w, 400, "subject and body required")
		return
	}
	out, err := oneJSON(r.Context(), `INSERT INTO outreach (company_id, contact_id, subject, body, follow_up_at, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6,''), $7) RETURNING *`,
		in.CompanyID, in.ContactID, in.Subject, in.Body, in.FollowUpAt, in.Notes, actor(r))
	created(w, out, err)
}

// updateOutreach edits a draft or moves it through draft → approved → sent → replied.
// Only a human (admin token) may approve, mark sent or touch a non-draft message.
func updateOutreach(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status     *string `json:"status"`
		Subject    *string `json:"subject"`
		Body       *string `json:"body"`
		Notes      *string `json:"notes"`
		FollowUpAt *string `json:"follow_up_at"`
	}
	if !decode(w, r, &in) {
		return
	}
	ctx, id := r.Context(), pathID(r)
	var current string
	if err := db.QueryRow(ctx, `SELECT status FROM outreach WHERE id = $1`, id).Scan(&current); err != nil {
		respond(w, nil, err)
		return
	}
	if !isAdmin(r) && (current != "draft" || (in.Status != nil && *in.Status != "draft")) {
		fail(w, 403, "agents may only edit drafts; approving and sending needs a human")
		return
	}
	if in.FollowUpAt != nil && *in.FollowUpAt == "" {
		in.FollowUpAt = nil
	}
	_, err := db.Exec(ctx, `UPDATE outreach SET status = coalesce($2, status), subject = coalesce($3, subject),
		body = coalesce($4, body), notes = coalesce($5, notes), follow_up_at = coalesce($6::date, follow_up_at),
		sent_at = CASE WHEN $2 = 'sent' AND sent_at IS NULL THEN now() ELSE sent_at END, updated_at = now() WHERE id = $1`,
		id, in.Status, in.Subject, in.Body, in.Notes, in.FollowUpAt)
	if err != nil {
		respond(w, nil, err)
		return
	}
	if in.Status != nil { // reflect outreach in the pipeline, only moving forward
		next := map[string]string{"sent": "contacted", "replied": "replied"}[*in.Status]
		if next != "" {
			db.Exec(ctx, `UPDATE companies SET status = $2, updated_at = now() WHERE id = (SELECT company_id FROM outreach WHERE id = $1)
				AND array_position(ARRAY['discovered','researching','qualified','ready','contacted','replied'], status)
				  < array_position(ARRAY['discovered','researching','qualified','ready','contacted','replied'], $2)`, id, next)
		}
	}
	out, err := oneJSON(ctx, outreachSelect+" WHERE ou.id = $1", id)
	respond(w, out, err)
}

func validateDims(dims map[string]float64) string {
	for _, k := range dimensionKeys {
		v, ok := dims[k]
		if !ok || v < 0 || v > 100 {
			return "dimensions must include " + strings.Join(dimensionKeys, ", ") + " (each 0–100)"
		}
	}
	return ""
}

func braveConfigured() bool { return os.Getenv("BRAVE_API_KEY") != "" }

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
