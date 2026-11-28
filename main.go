package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

var (
	db      *pgxpool.Pool
	dataDir string
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp-stdio" {
		runStdio()
		return
	}
	loadDotEnv(".env")
	adminToken, agentToken := os.Getenv("ADMIN_TOKEN"), os.Getenv("AGENT_TOKEN")
	if len(adminToken) < 16 || len(agentToken) < 16 || adminToken == agentToken {
		log.Fatal("ADMIN_TOKEN and AGENT_TOKEN must be set, distinct, and >= 16 chars")
	}
	dataDir = env("DATA_DIR", "data")

	ctx := context.Background()
	var err error
	db, err = pgxpool.New(ctx, env("DATABASE_URL", "postgres://okane:okane@localhost:5432/okane?sslmode=disable"))
	if err != nil {
		log.Fatal(err)
	}
	if _, err = db.Exec(ctx, schema); err != nil {
		log.Fatal("schema: ", err)
	}

	mux := http.NewServeMux()
	routes(mux)
	oauthRoutes(mux)
	screenshotRoutes(mux)
	siteRoutes(mux)
	mux.Handle("/mcp", mcpHandler(mux))

	go publicationWorker(ctx)
	go websiteWorker(ctx)
	go scheduler(ctx)

	addr := ":" + env("PORT", "8090")
	log.Println("api listening on", addr)
	log.Fatal(http.ListenAndServe(addr, auth(mux, adminToken, agentToken)))
}

func routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
	mux.HandleFunc("GET /api/stats", stats)

	mux.HandleFunc("GET /api/companies", listCompanies)
	mux.HandleFunc("POST /api/companies", createCompany)
	mux.HandleFunc("GET /api/companies/{id}", getCompany)
	mux.HandleFunc("PATCH /api/companies/{id}", updateCompany)
	mux.HandleFunc("POST /api/companies/{id}/facts", createFact)

	mux.HandleFunc("GET /api/signals", listSignals)
	mux.HandleFunc("POST /api/signals", createSignal)

	mux.HandleFunc("GET /api/publications", listPublications)
	mux.HandleFunc("POST /api/publications", createPublication)
	mux.HandleFunc("GET /api/publications/{id}", getPublication)
	mux.HandleFunc("PATCH /api/publications/{id}", updatePublication)
	mux.HandleFunc("GET /api/publications/{id}/pages/{page}", publicationPage)
	mux.HandleFunc("GET /api/publications/{id}/file", publicationFile)
	mux.HandleFunc("POST /api/publications/{id}/analyses", createPublicationAnalysis)
	mux.HandleFunc("POST /api/discovery/publications", runPublicationDiscovery)
	mux.HandleFunc("GET /api/discovery/runs", listRuns)

	mux.HandleFunc("GET /api/websites", listWebsites)
	mux.HandleFunc("POST /api/websites", createWebsite)
	mux.HandleFunc("GET /api/websites/{id}", getWebsite)
	mux.HandleFunc("POST /api/websites/{id}/audit", reauditWebsite)
	mux.HandleFunc("POST /api/websites/{id}/analyses", createWebsiteAnalysis)

	mux.HandleFunc("GET /api/opportunities", listOpportunities)
	mux.HandleFunc("POST /api/opportunities", createOpportunity)
	mux.HandleFunc("PATCH /api/opportunities/{id}", reviewOpportunity)

	mux.HandleFunc("GET /api/contacts", listContacts)
	mux.HandleFunc("POST /api/contacts", createContact)

	mux.HandleFunc("GET /api/outreach", listOutreach)
	mux.HandleFunc("POST /api/outreach", createOutreach)
	mux.HandleFunc("PATCH /api/outreach/{id}", updateOutreach)

	mux.HandleFunc("GET /api/settings", getSettings)
	mux.HandleFunc("PUT /api/settings", putSettings)
}

// ---- auth ----
// Two bearer tokens: ADMIN_TOKEN (dashboard, human decisions) and AGENT_TOKEN (external agents / MCP).
// Agents can read and write data but cannot approve/send outreach, review opportunities, or change settings.

type ctxKey struct{}

func auth(next http.Handler, adminToken, agentToken string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		var role string
		switch {
		case subtle.ConstantTimeCompare([]byte(tok), []byte(adminToken)) == 1:
			role = "admin"
		case subtle.ConstantTimeCompare([]byte(tok), []byte(agentToken)) == 1:
			role = "agent"
		default:
			name, ok := oauthAgent(r.Context(), tok)
			if !ok {
				challenge(w, r) // 401 + WWW-Authenticate → OAuth discovery
				return
			}
			role = "agent"
			r.Header.Set("X-Actor", "oauth:"+name)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, role)))
	})
}

func isAdmin(r *http.Request) bool { return r.Context().Value(ctxKey{}) == "admin" }

// actor is stored in created_by columns: "agent:claude", "admin:dashboard", ...
func actor(r *http.Request) string {
	role, _ := r.Context().Value(ctxKey{}).(string)
	name := r.Header.Get("X-Actor")
	if name == "" {
		name = "unknown"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return role + ":" + name
}

func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !isAdmin(r) {
		fail(w, 403, "this action needs a human (admin token)")
		return false
	}
	return true
}

// ---- companies ----

type Company struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Domain       *string   `json:"domain"`
	Website      *string   `json:"website"`
	Industry     *string   `json:"industry"`
	Country      *string   `json:"country"`
	City         *string   `json:"city"`
	Description  *string   `json:"description"`
	SizeClass    *string   `json:"size_class" db:"size_class"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
	Score        *int      `json:"score"`
	Priority     *string   `json:"priority"`
	Category     *string   `json:"category"`
	LatestSignal *string   `json:"latest_signal" db:"latest_signal"`
	Sources      []string  `json:"sources"`
}

// sourcesExpr = which discovery engines produced evidence for the company.
const sourcesExpr = `array_remove(ARRAY[
	CASE WHEN EXISTS (SELECT 1 FROM publications p WHERE p.company_id = c.id) THEN 'publication' END,
	CASE WHEN EXISTS (SELECT 1 FROM websites w WHERE w.company_id = c.id) THEN 'website' END,
	CASE WHEN EXISTS (SELECT 1 FROM signals s WHERE s.company_id = c.id) THEN 'demand' END], NULL)`

// Score = best of the latest opportunity per service category (history kept, only latest counts;
// rejected opportunities are ignored).
const companyCols = `c.id, c.name, c.domain, c.website, c.industry, c.country, c.city, c.description,
	c.size_class, c.status, c.created_at, c.updated_at, b.score, b.priority, b.category,
	(SELECT title FROM signals s WHERE s.company_id = c.id ORDER BY discovered_at DESC LIMIT 1) AS latest_signal,
	` + sourcesExpr + ` AS sources`

const companyFrom = ` FROM companies c LEFT JOIN LATERAL (
	SELECT score, priority, service_category AS category FROM (
		SELECT DISTINCT ON (service_category) score, priority, service_category, review_status FROM opportunities o
		WHERE o.company_id = c.id ORDER BY service_category, created_at DESC) t
	WHERE review_status <> 'rejected' ORDER BY score DESC LIMIT 1) b ON true`

func listCompanies(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("(c.name ILIKE '%' || $? || '%' OR c.domain ILIKE '%' || $? || '%')", q.Get("q"))
	f.add("c.status = $?", q.Get("status"))
	f.add("c.industry ILIKE $?", q.Get("industry"))
	f.add("c.country ILIKE $?", q.Get("country"))
	f.add("c.size_class ILIKE $?", q.Get("size"))
	f.add("b.priority = $?", q.Get("priority"))
	f.add("b.category = $?", q.Get("category"))
	f.add("coalesce(b.score, 0) >= $?::int", q.Get("min_score"))
	f.add("EXISTS (SELECT 1 FROM signals s WHERE s.company_id = c.id AND s.type = $?)", q.Get("signal_type"))
	f.add("EXISTS (SELECT 1 FROM publications p WHERE p.company_id = c.id AND p.category = $?)", q.Get("publication_type"))
	f.add(`EXISTS (SELECT 1 FROM websites w JOIN LATERAL (SELECT overall_score FROM website_analyses a
		WHERE a.website_id = w.id ORDER BY created_at DESC LIMIT 1) a ON true
		WHERE w.company_id = c.id AND a.overall_score <= $?::int)`, q.Get("max_web_score"))
	f.add("$? = ANY("+sourcesExpr+")", q.Get("source"))
	if q.Get("prospects") == "1" { // prospects = has a live opportunity or moved past discovery
		f.where = append(f.where, "(b.score IS NOT NULL OR c.status NOT IN ('discovered','researching'))")
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, _ := db.Query(r.Context(), `SELECT `+companyCols+companyFrom+f.sql()+
		` ORDER BY b.score DESC NULLS LAST, c.updated_at DESC LIMIT `+strconv.Itoa(limit), f.args...)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByName[Company])
	respond(w, list, err)
}

func getCompany(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	c, err := fetchCompany(ctx, "c.id = $1", id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	out := map[string]any{"company": c}
	for key, sql := range map[string]string{
		"signals":       `SELECT * FROM signals WHERE company_id = $1 ORDER BY discovered_at DESC`,
		"facts":         `SELECT * FROM company_facts WHERE company_id = $1 ORDER BY collected_at DESC`,
		"publications":  publicationSelect + ` WHERE p.company_id = $1 ORDER BY p.year DESC NULLS LAST, p.discovered_at DESC`,
		"websites":      websiteSelect + ` WHERE w.company_id = $1`,
		"opportunities": `SELECT * FROM opportunities WHERE company_id = $1 ORDER BY created_at DESC`,
		"contacts":      `SELECT * FROM contacts WHERE company_id = $1 ORDER BY created_at DESC`,
		"outreach":      `SELECT * FROM outreach WHERE company_id = $1 ORDER BY created_at DESC`,
	} {
		if out[key], err = queryJSON(ctx, sql, id); err != nil {
			respond(w, nil, err)
			return
		}
	}
	writeJSON(w, 200, out)
}

func fetchCompany(ctx context.Context, cond string, arg any) (Company, error) {
	rows, _ := db.Query(ctx, `SELECT `+companyCols+companyFrom+` WHERE `+cond, arg)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[Company])
}

type companyInput struct {
	Name, Website, Industry, Country, City, Description string
	SizeClass                                           string `json:"size_class"`
}

// createCompany dedups on normalized domain: an existing match is returned with 200 instead of inserting.
func createCompany(w http.ResponseWriter, r *http.Request) {
	var in companyInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Name) == "" {
		fail(w, 400, "name required")
		return
	}
	c, dup, err := upsertCompany(r.Context(), in)
	if err != nil {
		respond(w, nil, err)
		return
	}
	code := 201
	if dup {
		code = 200
	}
	writeJSON(w, code, map[string]any{"company": c, "duplicate": dup})
}

func upsertCompany(ctx context.Context, in companyInput) (Company, bool, error) {
	domain := normalizeDomain(in.Website)
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO companies (name, domain, website, industry, country, city, description, size_class)
		VALUES ($1, NULLIF($2,''), NULLIF($3,''), NULLIF($4,''), NULLIF($5,''), NULLIF($6,''), NULLIF($7,''), NULLIF($8,''))
		ON CONFLICT (domain) DO NOTHING RETURNING id`,
		strings.TrimSpace(in.Name), domain, in.Website, in.Industry, in.Country, in.City, in.Description, in.SizeClass).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) { // conflict → duplicate
		c, err := fetchCompany(ctx, "c.domain = $1", domain)
		return c, true, err
	}
	if err != nil {
		return Company{}, false, err
	}
	c, err := fetchCompany(ctx, "c.id = $1", id)
	return c, false, err
}

// updateCompany patches status and/or profile fields; omitted fields are untouched.
func updateCompany(w http.ResponseWriter, r *http.Request) {
	var in map[string]*string
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in) == 0 {
		fail(w, 400, "json object with fields to update required")
		return
	}
	sets, args := []string{"updated_at = now()"}, []any{}
	for _, col := range []string{"status", "name", "industry", "country", "city", "description", "size_class"} {
		if v, ok := in[col]; ok {
			args = append(args, v)
			sets = append(sets, col+" = $"+strconv.Itoa(len(args)))
		}
	}
	args = append(args, pathID(r))
	tag, err := db.Exec(r.Context(), `UPDATE companies SET `+strings.Join(sets, ", ")+` WHERE id = $`+strconv.Itoa(len(args)), args...)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	c, err := fetchCompany(r.Context(), "c.id = $1", pathID(r))
	respond(w, c, err)
}

// normalizeDomain turns "https://www.Acme.co.id/about" or "acme.co.id" into "acme.co.id".
func normalizeDomain(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

// ---- stats ----

func stats(w http.ResponseWriter, r *http.Request) {
	var out json.RawMessage
	err := db.QueryRow(r.Context(), `SELECT json_build_object(
		'companies', (SELECT count(*) FROM companies),
		'publications', (SELECT count(*) FROM publications WHERE status = 'processed'),
		'publications_analyzed', (SELECT count(DISTINCT publication_id) FROM publication_analyses),
		'websites', (SELECT count(*) FROM websites WHERE status = 'audited'),
		'new_signals_7d', (SELECT count(*) FROM signals WHERE discovered_at > now() - interval '7 days'),
		'high_priority', (SELECT count(DISTINCT company_id) FROM opportunities WHERE priority = 'high' AND review_status <> 'rejected'),
		'pending_review', (SELECT count(*) FROM opportunities WHERE review_status = 'pending'),
		'drafts', (SELECT count(*) FROM outreach WHERE status = 'draft'),
		'pipeline', (SELECT coalesce(json_object_agg(status, n), '{}') FROM (SELECT status, count(*) n FROM companies GROUP BY status) t),
		'by_industry', (SELECT coalesce(json_agg(t), '[]') FROM (SELECT coalesce(industry,'Unknown') AS label, count(*) AS value
			FROM companies GROUP BY 1 ORDER BY 2 DESC LIMIT 8) t),
		'by_country', (SELECT coalesce(json_agg(t), '[]') FROM (SELECT coalesce(country,'Unknown') AS label, count(*) AS value
			FROM companies GROUP BY 1 ORDER BY 2 DESC LIMIT 8) t),
		'by_category', (SELECT coalesce(json_agg(t), '[]') FROM (SELECT service_category AS label, count(DISTINCT company_id) AS value
			FROM opportunities WHERE review_status <> 'rejected' GROUP BY 1 ORDER BY 2 DESC) t),
		'score_histogram', (SELECT json_agg(json_build_object('label', b*10 || '–' || b*10+9, 'value',
			(SELECT count(*) FROM opportunities WHERE review_status <> 'rejected' AND least(score/10, 9) = b)) ORDER BY b)
			FROM generate_series(0, 9) b),
		'discovery_trend', (SELECT json_agg(json_build_object('label', to_char(wk, 'Mon DD'),
			'companies', (SELECT count(*) FROM companies WHERE date_trunc('week', created_at) = wk),
			'publications', (SELECT count(*) FROM publications WHERE date_trunc('week', discovered_at) = wk),
			'signals', (SELECT count(*) FROM signals WHERE date_trunc('week', discovered_at) = wk)) ORDER BY wk)
			FROM generate_series(date_trunc('week', now()) - interval '11 weeks', date_trunc('week', now()), interval '1 week') wk)
	)`).Scan(&out)
	respond(w, out, err)
}

// ---- helpers ----

// filter builds a WHERE clause; "$?" in a condition becomes the next positional arg. Empty values are skipped.
type filter struct {
	where []string
	args  []any
}

func (f *filter) add(cond string, v string) {
	if v == "" {
		return
	}
	f.args = append(f.args, v)
	f.where = append(f.where, strings.ReplaceAll(cond, "$?", "$"+strconv.Itoa(len(f.args))))
}

func (f *filter) sql() string {
	if len(f.where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.where, " AND ")
}

// queryJSON lets Postgres serialize a result set as a JSON array.
func queryJSON(ctx context.Context, sql string, args ...any) (json.RawMessage, error) {
	var b []byte
	err := db.QueryRow(ctx, `SELECT coalesce(json_agg(t), '[]') FROM (`+sql+`) t`, args...).Scan(&b)
	return b, err
}

// oneJSON returns a single row (SELECT or INSERT ... RETURNING) as a JSON object, or pgx.ErrNoRows.
func oneJSON(ctx context.Context, sql string, args ...any) (json.RawMessage, error) {
	var b []byte
	err := db.QueryRow(ctx, `WITH t AS (`+sql+`) SELECT row_to_json(t) FROM t`, args...).Scan(&b)
	return b, err
}

func listJSON(w http.ResponseWriter, r *http.Request, sql string, f filter, order string) {
	out, err := queryJSON(r.Context(), sql+f.sql()+" "+order, f.args...)
	respond(w, out, err)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, 400, "invalid json: "+err.Error())
		return false
	}
	return true
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func respond(w http.ResponseWriter, v any, err error) {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		writeJSON(w, 200, v)
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 404, "not found")
	case errors.As(err, &pg) && pg.Code[:2] == "23": // integrity violation: bad FK, check, unique
		fail(w, 400, pg.Message)
	case errors.As(err, &pg) && pg.Code[:2] == "22": // bad input syntax / range
		fail(w, 400, "invalid input: "+pg.Message)
	default:
		log.Println("error:", err)
		fail(w, 500, "internal error")
	}
}

// pathID returns 0 for non-numeric ids, which then simply match no row (404).
func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// loadDotEnv sets KEY=VALUE lines from path without overriding real env vars.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		if _, set := os.LookupEnv(strings.TrimSpace(k)); !set {
			os.Setenv(strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`))
		}
	}
}
