package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
)

// Prospect redesign sites: an agent (or human) publishes one self-contained HTML page per company, served at
// {SITE_BASE_URL}/site/{slug}?key={6 chars}. The page is untrusted code, so it is served from its own host with a
// strict CSP (no network access, no forms, framing only by the dashboard) and never sees dashboard credentials.

const maxSiteHTML = 1 << 20

func siteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/companies/{id}/site", getSite)
	mux.HandleFunc("PUT /api/companies/{id}/site/brief", putSiteBrief)
	mux.HandleFunc("POST /api/companies/{id}/site/publish", publishSite)
	mux.HandleFunc("PUT /api/companies/{id}/site/slug", putSiteSlug)          // change the address; old one redirects
	mux.HandleFunc("POST /api/companies/{id}/site/rotate-key", rotateSiteKey) // admin
	mux.HandleFunc("PATCH /api/companies/{id}/site", setSitePublished)        // admin: unpublish / go live
	mux.HandleFunc("GET /site/{slug}", serveSite)                             // public, key-gated: black bar + framed page
	mux.HandleFunc("GET /site/{slug}/page", serveSitePage)                    // the framed page itself (iframe only)
	mux.HandleFunc("/site/", notFoundHandler)                                 // anything else under /site/
	mux.HandleFunc("/site-not-found", notFoundHandler)                        // target of the Caddy fallback on the sites host
}

type siteRow struct {
	ID             int64     `json:"id"`
	CompanyID      int64     `json:"company_id" db:"company_id"`
	Slug           string    `json:"slug"`
	Key            string    `json:"key"`
	Brief          string    `json:"brief"`
	Published      bool      `json:"published"`
	CurrentVersion int       `json:"current_version" db:"current_version"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time `json:"updated_at" db:"updated_at"`
	URL            string    `json:"url" db:"-"`
}

const siteCols = `id, company_id, slug, key, brief, published, current_version, created_at, updated_at`

func siteBase() string {
	return strings.TrimRight(env("SITE_BASE_URL", "https://dev.stelarlab.co"), "/")
}

func siteURL(slug, key string) string { return siteBase() + "/site/" + slug + "?key=" + key }

func loadSite(ctx context.Context, companyID int64) (siteRow, error) {
	rows, _ := db.Query(ctx, `SELECT `+siteCols+` FROM sites WHERE company_id = $1`, companyID)
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[siteRow])
	s.URL = siteURL(s.Slug, s.Key)
	return s, err
}

// ---- slug + key ----

// slugify: "Bank Mandiri (Persero) Tbk" → "bank-mandiri-persero-tbk"; accents folded; "" if nothing ASCII is left.
func slugify(name string) string {
	var b strings.Builder
	dash := true
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r >= 0x300 && r <= 0x36f: // combining accent marks left over from NFD
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	return s
}

const keyAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// siteKeyLen: 36^6 ≈ 2.2 billion keys.
const siteKeyLen = 6

// newSiteKey returns siteKeyLen random [a-z0-9] characters without modulo bias (rejects bytes ≥ 252 = 7×36).
func newSiteKey() string {
	out := make([]byte, 0, siteKeyLen)
	buf := make([]byte, 16)
	for len(out) < siteKeyLen {
		rand.Read(buf)
		for _, b := range buf {
			if b < 252 && len(out) < siteKeyLen {
				out = append(out, keyAlphabet[int(b)%36])
			}
		}
	}
	return string(out)
}

// ensureSite returns the company's site, creating it (slug + key) on first use.
func ensureSite(ctx context.Context, companyID int64) (siteRow, error) {
	if s, err := loadSite(ctx, companyID); err == nil {
		return s, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	var name string
	if err := db.QueryRow(ctx, `SELECT name FROM companies WHERE id = $1`, companyID).Scan(&name); err != nil {
		return siteRow{}, err // unknown company → ErrNoRows → 404
	}
	base := slugify(name)
	if base == "" {
		base = "company-" + strconv.FormatInt(companyID, 10)
	}
	for i := 1; i <= 50; i++ {
		slug := base
		if i > 1 {
			slug = base + "-" + strconv.Itoa(i)
		}
		var id int64
		err := db.QueryRow(ctx, `INSERT INTO sites (company_id, slug, key) VALUES ($1, $2, $3) ON CONFLICT (slug) DO NOTHING RETURNING id`,
			companyID, slug, newSiteKey()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // slug taken: try the next suffix
		}
		if err != nil { // company_id unique violation = a concurrent request created it first
			if s, e2 := loadSite(ctx, companyID); e2 == nil {
				return s, nil
			}
			return siteRow{}, err
		}
		return loadSite(ctx, companyID)
	}
	return siteRow{}, errors.New("could not allocate a slug")
}

// ---- address (slug) ----

var reSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// errSlug is a user-facing problem with a requested address (→ 400).
type errSlug string

func (e errSlug) Error() string { return string(e) }

// cleanSlug normalises what a person or agent typed ("Kedawung Setia" → "kedawung-setia") and validates it.
func cleanSlug(in string) (string, error) {
	s := strings.TrimSpace(strings.ToLower(in))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "/site/"), "/")
	if !reSlug.MatchString(s) { // not already clean → try to make it clean (spaces, underscores, accents)
		s = slugify(s)
	}
	switch {
	case s == "":
		return "", errSlug("address must contain letters or numbers (a-z, 0-9, single hyphens)")
	case len(s) < 3 || len(s) > 60:
		return "", errSlug("address must be 3–60 characters")
	case !reSlug.MatchString(s):
		return "", errSlug("address may only use a-z, 0-9 and single hyphens")
	}
	return s, nil
}

// changeSlug points the site at a new address. The old address stays valid as an alias (redirects, key still
// required), so links already sent to prospects keep working. Returns the (possibly unchanged) site.
func changeSlug(ctx context.Context, s siteRow, want string) (siteRow, error) {
	slug, err := cleanSlug(want)
	if err != nil {
		return s, err
	}
	if slug == s.Slug {
		return s, nil
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return s, err
	}
	defer tx.Rollback(ctx)
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE slug = $1 AND id <> $2)
		OR EXISTS (SELECT 1 FROM site_aliases WHERE slug = $1 AND site_id <> $2)`, slug, s.ID).Scan(&taken); err != nil {
		return s, err
	}
	if taken {
		return s, errSlug("address \"" + slug + "\" is already used by another site; pick a different one")
	}
	// own alias being reclaimed: remove it, then the current slug becomes the alias
	if _, err := tx.Exec(ctx, `DELETE FROM site_aliases WHERE slug = $1 AND site_id = $2`, slug, s.ID); err != nil {
		return s, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO site_aliases (slug, site_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, s.Slug, s.ID); err != nil {
		return s, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sites SET slug = $2, updated_at = now() WHERE id = $1`, s.ID, slug); err != nil {
		return s, err
	}
	if err := tx.Commit(ctx); err != nil {
		return s, err
	}
	return loadSite(ctx, s.CompanyID)
}

func putSiteSlug(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Slug string `json:"slug"`
	}
	if !decode(w, r, &in) {
		return
	}
	s, err := ensureSite(r.Context(), pathID(r))
	if err == nil {
		_, err = changeSlug(r.Context(), s, in.Slug)
	}
	var es errSlug
	if errors.As(err, &es) {
		fail(w, 400, es.Error())
		return
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := siteView(r.Context(), pathID(r), false, 0)
	respond(w, out, err)
}

// ---- validation ----

var (
	reHTMLDoc    = regexp.MustCompile(`(?i)<!doctype html|<html[\s>]`)
	reExtScript  = regexp.MustCompile(`(?is)<script\b[^>]*\bsrc\s*=`)
	reMetaRefr   = regexp.MustCompile(`(?is)<meta\b[^>]*http-equiv\s*=\s*["']?refresh`)
	reViewport   = regexp.MustCompile(`(?is)<meta\b[^>]*name\s*=\s*["']?viewport`)
	reTitle      = regexp.MustCompile(`(?is)<title[^>]*>\s*\S`)
	reLang       = regexp.MustCompile(`(?is)<html\b[^>]*\blang\s*=`)
	reLink       = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	reHref       = regexp.MustCompile(`(?is)\bhref\s*=\s*["']?(https?://[^"'\s>]+)`)
	reHTTPAsset  = regexp.MustCompile(`(?i)\bsrc\s*=\s*["']http://`)
	reFormOrComp = regexp.MustCompile(`(?i)<(form|iframe|object|embed)\b`)
)

// lintSiteHTML returns hard errors (page is rejected) and warnings (published, but something will not work under the CSP).
func lintSiteHTML(html string) (errs, warns []string) {
	switch {
	case strings.TrimSpace(html) == "":
		return []string{"html is empty"}, nil
	case len(html) > maxSiteHTML:
		return []string{fmt.Sprintf("html is %d bytes; the limit is %d", len(html), maxSiteHTML)}, nil
	case !utf8.ValidString(html):
		return []string{"html must be valid UTF-8"}, nil
	case !reHTMLDoc.MatchString(html):
		errs = append(errs, "html must be a full document (<!doctype html><html>…)")
	}
	if reExtScript.MatchString(html) {
		errs = append(errs, "external <script src> is not allowed: the page is self-contained (inline <script> is fine)")
	}
	if reMetaRefr.MatchString(html) {
		errs = append(errs, "<meta http-equiv=refresh> redirects are not allowed")
	}
	if len(errs) > 0 {
		return errs, nil
	}
	if !reViewport.MatchString(html) {
		warns = append(warns, `missing <meta name="viewport" content="width=device-width, initial-scale=1"> — the page will not be mobile-friendly`)
	}
	if !reTitle.MatchString(html) {
		warns = append(warns, "missing <title>")
	}
	if !reLang.MatchString(html) {
		warns = append(warns, `missing lang on <html> (accessibility)`)
	}
	for _, l := range reLink.FindAllString(html, -1) {
		if m := reHref.FindStringSubmatch(l); m != nil && strings.Contains(strings.ToLower(l), "stylesheet") {
			if u, err := url.Parse(m[1]); err != nil || u.Host != "fonts.googleapis.com" {
				warns = append(warns, "external stylesheet "+m[1]+" is blocked by the CSP (only fonts.googleapis.com is allowed); inline the CSS")
			}
		}
	}
	if reHTTPAsset.MatchString(html) {
		warns = append(warns, "http:// images are blocked; use https:// or data: URLs")
	}
	if m := reFormOrComp.FindStringSubmatch(html); m != nil {
		warns = append(warns, "<"+strings.ToLower(m[1])+"> will not work: forms can't submit and embeds are blocked on preview pages")
	}
	return nil, warns
}

// ---- authenticated API ----

type versionMeta struct {
	Version   int       `json:"version"`
	Note      *string   `json:"note"`
	CreatedBy *string   `json:"created_by" db:"created_by"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	Bytes     int       `json:"bytes"`
}

// siteView = site + version list (+ optional html of one version).
func siteView(ctx context.Context, companyID int64, includeHTML bool, version int) (map[string]any, error) {
	s, err := loadSite(ctx, companyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]any{"site": nil, "versions": []versionMeta{}}, nil
	}
	if err != nil {
		return nil, err
	}
	rows, _ := db.Query(ctx, `SELECT version, note, created_by, created_at, octet_length(html) AS bytes
		FROM site_versions WHERE site_id = $1 ORDER BY version DESC`, s.ID)
	vs, err := pgx.CollectRows(rows, pgx.RowToStructByName[versionMeta])
	if err != nil {
		return nil, err
	}
	arows, _ := db.Query(ctx, `SELECT slug FROM site_aliases WHERE site_id = $1 ORDER BY created_at`, s.ID)
	aliases, err := pgx.CollectRows(arows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := map[string]any{"site": s, "versions": vs, "previous_addresses": aliases}
	if includeHTML {
		if version == 0 {
			version = s.CurrentVersion
		}
		var html string
		if err := db.QueryRow(ctx, `SELECT html FROM site_versions WHERE site_id = $1 AND version = $2`, s.ID, version).Scan(&html); err != nil {
			return nil, err
		}
		out["html"], out["html_version"] = html, version
	}
	return out, nil
}

func getSite(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, _ := strconv.Atoi(q.Get("version"))
	inc := q.Get("include_html") == "1" || q.Get("include_html") == "true" || v > 0
	out, err := siteView(r.Context(), pathID(r), inc, v)
	respond(w, out, err)
}

func putSiteBrief(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Brief string `json:"brief"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if !decode(w, r, &in) {
		return
	}
	if len(in.Brief) > 20000 {
		fail(w, 400, "brief is limited to 20000 characters")
		return
	}
	s, err := ensureSite(r.Context(), pathID(r))
	if err == nil {
		_, err = db.Exec(r.Context(), `UPDATE sites SET brief = $2, updated_at = now() WHERE id = $1`, s.ID, strings.TrimSpace(in.Brief))
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := siteView(r.Context(), pathID(r), false, 0)
	respond(w, out, err)
}

// publishSite stores a new version. The first publish makes the site live; after a human unpublished it, new
// versions are saved but stay offline until a human goes live again (an agent can't override that decision).
func publishSite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HTML string `json:"html"`
		Note string `json:"note"`
		Slug string `json:"slug"` // optional: change the address at the same time
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSiteHTML*2)
	if !decode(w, r, &in) {
		return
	}
	if errs, _ := lintSiteHTML(in.HTML); len(errs) > 0 {
		fail(w, 400, strings.Join(errs, "; "))
		return
	}
	_, warns := lintSiteHTML(in.HTML)
	if warns == nil {
		warns = []string{} // JSON [] not null
	}
	ctx := r.Context()
	s, err := ensureSite(ctx, pathID(r))
	if err == nil && strings.TrimSpace(in.Slug) != "" {
		s, err = changeSlug(ctx, s, in.Slug) // before publishing: a bad address rejects the whole request
	}
	var es errSlug
	if errors.As(err, &es) {
		fail(w, 400, es.Error())
		return
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		respond(w, nil, err)
		return
	}
	defer tx.Rollback(ctx)
	var ver int
	if err := tx.QueryRow(ctx, `UPDATE sites SET current_version = current_version + 1, updated_at = now(),
		published = CASE WHEN current_version = 0 THEN true ELSE published END WHERE id = $1 RETURNING current_version`, s.ID).Scan(&ver); err != nil {
		respond(w, nil, err)
		return
	}
	if _, err := tx.Exec(ctx, `INSERT INTO site_versions (site_id, version, html, note, created_by) VALUES ($1, $2, $3, NULLIF($4,''), $5)`,
		s.ID, ver, in.HTML, truncate(in.Note, 500), actor(r)); err != nil {
		respond(w, nil, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := siteView(ctx, pathID(r), false, 0)
	if err == nil {
		out["version"], out["warnings"] = ver, warns
		if site, _ := loadSite(ctx, pathID(r)); !site.Published {
			out["warnings"] = append(warns, "site is unpublished by a human: this version is saved but not live until it is published again in the dashboard")
		}
	}
	respond(w, out, err)
}

func rotateSiteKey(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	s, err := loadSite(r.Context(), pathID(r))
	if err == nil {
		key := newSiteKey()
		for key == s.Key {
			key = newSiteKey()
		}
		_, err = db.Exec(r.Context(), `UPDATE sites SET key = $2, updated_at = now() WHERE id = $1`, s.ID, key)
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := siteView(r.Context(), pathID(r), false, 0)
	respond(w, out, err)
}

func setSitePublished(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	var in struct {
		Published *bool `json:"published"`
	}
	if !decode(w, r, &in) || in.Published == nil {
		if in.Published == nil {
			fail(w, 400, "published (true|false) required")
		}
		return
	}
	tag, err := db.Exec(r.Context(), `UPDATE sites SET published = $2 AND current_version > 0, updated_at = now() WHERE company_id = $1`, pathID(r), *in.Published)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := siteView(r.Context(), pathID(r), false, 0)
	respond(w, out, err)
}

// ---- public page ----

// siteAncestors: who may frame our pages — ourselves (the bar wraps the page) and the dashboard preview.
func siteAncestors() string {
	return "'self' " + env("SITE_FRAME_ANCESTORS", "https://okane.stelarlab.co")
}

// siteCSP is the policy for the agent-written page: inline styles/scripts only, no network, no forms.
func siteCSP() string {
	return "default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; " +
		"img-src data: https:; script-src 'unsafe-inline'; connect-src 'none'; form-action 'none'; base-uri 'none'; " +
		"frame-ancestors " + siteAncestors()
}

// shellCSP is the policy for our wrapper page (bar + iframe of the page above).
func shellCSP() string {
	return "default-src 'none'; style-src 'unsafe-inline'; img-src data:; frame-src 'self'; base-uri 'none'; form-action 'none'; " +
		"frame-ancestors " + siteAncestors()
}

func siteHeaders(w http.ResponseWriter, csp string) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store, no-transform") // no-transform: Cloudflare must not inject analytics/rewrite HTML
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
}

// siteGate limits failed key attempts per client IP (6 chars ≈ 2.2 billion keys; the limit makes guessing hopeless).
// ponytail: in memory, one process; the IP header is trusted because only Caddy can reach the container.
var siteGate = &ipGate{max: 10, window: 10 * time.Minute, fails: map[string][]time.Time{}}

type ipGate struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
}

func (g *ipGate) recent(ip string, now time.Time) []time.Time {
	keep := g.fails[ip][:0]
	for _, t := range g.fails[ip] {
		if now.Sub(t) < g.window {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(g.fails, ip)
	} else {
		g.fails[ip] = keep
	}
	return keep
}

func (g *ipGate) allow(ip string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.recent(ip, time.Now())) < g.max
}

func (g *ipGate) fail(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if len(g.fails) > 10000 { // bound memory under a distributed scan
		for k := range g.fails {
			g.recent(k, now)
		}
	}
	g.fails[ip] = append(g.recent(ip, now), now)
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("CF-Connecting-IP"); v != "" {
		return v
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

//go:embed assets/not-found.svg
var notFoundSVG string

// pageTmpl: the "Not found" / "Too many attempts" page. One body for every kind of failure so it can't reveal
// whether a site exists. Same black Stelar bar as the sites; theme-aware; no scripts.
var pageTmpl = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow"><title>{{.Title}}</title>
<style>
:root{color-scheme:light dark;--bg:#fff;--fg:#18181b;--muted:#71717a}
@media(prefers-color-scheme:dark){:root{--bg:#0a0a0b;--fg:#f4f4f5;--muted:#a1a1aa}}
html,body{margin:0;height:100%;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}
.bar{position:fixed;inset:0 0 auto 0;height:28px;z-index:2;background:#000;color:#d4d4d8;display:flex;align-items:center;justify-content:center;gap:6px;font:500 12px/1 system-ui,-apple-system,"Segoe UI",sans-serif}
.bar svg{width:12px;height:12px;fill:#f43f5e;flex:none}.bar a{display:flex;align-items:center;line-height:0}.bar img{height:14px;width:auto;display:block}
main{min-height:100%;box-sizing:border-box;padding:56px 24px 32px;display:flex;flex-direction:column;align-items:center;justify-content:center;text-align:center}
main>svg{width:min(240px,60vw);height:auto;margin-bottom:8px}
h1{margin:0;font-size:clamp(28px,6vw,40px);letter-spacing:-.02em}
p{margin:8px 0 0;color:var(--muted);max-width:32ch}
</style></head><body>
<div class="bar" role="note"><span>Made with</span>
<svg viewBox="0 0 24 24" role="img" aria-label="love"><path d="M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54L12 21.35z"/></svg>
<span>by</span><a href="https://stelarlab.co" target="_blank" rel="noopener"><img alt="Stelar" src="{{.Logo}}"></a></div>
<main>{{.Face}}<h1>{{.Heading}}</h1><p>{{.Message}}</p></main>
</body></html>`))

// renderStatus writes the styled page with the given status (404 / 429).
func renderStatus(w http.ResponseWriter, code int, heading, message string) {
	siteHeaders(w, shellCSP())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	pageTmpl.Execute(w, map[string]any{
		"Title": heading, "Heading": heading, "Message": message,
		"Face": template.HTML(notFoundSVG), // our own embedded asset, not user input
		"Logo": template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(stelarLogoSVG)),
	})
}

func notFound(w http.ResponseWriter) {
	renderStatus(w, 404, "Not found", "This page doesn't exist, or the link is no longer valid.")
}

// notFoundHandler: any other path on the sites host (/, /site/, /site/a/b/c, and Caddy's fallback for everything else).
func notFoundHandler(w http.ResponseWriter, r *http.Request) { notFound(w) }

var dummyKey = []byte("zzzzzz")

// lookupSite checks the rate limit and key and returns the live page HTML. Unknown slug, wrong key and unpublished all
// look identical (404) and all count as a failure. On !ok the response has already been written.
func lookupSite(w http.ResponseWriter, r *http.Request) (page, canonical string, ok bool) {
	ip := clientIP(r)
	if !siteGate.allow(ip) {
		w.Header().Set("Retry-After", "600")
		renderStatus(w, http.StatusTooManyRequests, "Too many attempts", "Please wait a few minutes before trying again.")
		return "", "", false
	}
	var key string
	var published bool
	err := db.QueryRow(r.Context(), `SELECT s.key, s.published, s.slug, v.html FROM sites s
		JOIN site_versions v ON v.site_id = s.id AND v.version = s.current_version
		WHERE s.slug = $1 OR s.id = (SELECT site_id FROM site_aliases WHERE slug = $1)`, r.PathValue("slug")).Scan(&key, &published, &canonical, &page)
	want := []byte(key)
	if err != nil {
		want = dummyKey // compare anyway so timing doesn't reveal whether the slug exists
	}
	match := subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("key")), want) == 1
	if err != nil || !published || !match {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			respond(w, nil, err)
			return "", "", false
		}
		siteGate.fail(ip)
		notFound(w)
		return "", "", false
	}
	return page, canonical, true
}

//go:embed assets/stelar-bar.svg
var stelarLogoSVG []byte

// shellTmpl wraps every published page: a fixed black bar ("Made with ♥ by Stelar") above the agent's page in an iframe.
// The bar lives outside the page so it can't be covered, moved or removed, and the page's own fixed headers / 100vh
// layouts behave normally inside the frame.
var shellTmpl = template.Must(template.New("shell").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow"><title>{{.Title}}</title>
<style>
html,body{margin:0;height:100%;background:#fff}
.bar{position:fixed;inset:0 0 auto 0;height:28px;z-index:2;background:#000;color:#d4d4d8;display:flex;align-items:center;justify-content:center;gap:6px;
font:500 12px/1 system-ui,-apple-system,"Segoe UI",sans-serif;letter-spacing:.01em}
.bar svg{width:12px;height:12px;fill:#f43f5e;flex:none}
.bar a{display:flex;align-items:center;line-height:0}
.bar img{height:14px;width:auto;display:block}
iframe{position:fixed;top:28px;left:0;width:100%;height:calc(100% - 28px);border:0;background:#fff}
</style></head><body>
<div class="bar" role="note"><span>Made with</span>
<svg viewBox="0 0 24 24" role="img" aria-label="love"><path d="M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54L12 21.35z"/></svg>
<span>by</span><a href="https://stelarlab.co" target="_blank" rel="noopener"><img alt="Stelar" src="{{.Logo}}"></a></div>
<iframe src="{{.Src}}" title="{{.Title}}" referrerpolicy="no-referrer" sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"></iframe>
</body></html>`))

var reDocTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func serveSite(w http.ResponseWriter, r *http.Request) {
	page, canonical, ok := lookupSite(w, r)
	if !ok {
		return
	}
	if canonical != r.PathValue("slug") { // an old address: send them to the current one
		siteHeaders(w, shellCSP())
		http.Redirect(w, r, "/site/"+canonical+"?key="+url.QueryEscape(r.URL.Query().Get("key")), http.StatusPermanentRedirect)
		return
	}
	title := "Website concept"
	if m := reDocTitle.FindStringSubmatch(page); m != nil && strings.TrimSpace(m[1]) != "" {
		title = truncate(strings.Join(strings.Fields(html.UnescapeString(m[1])), " "), 120)
	}
	siteHeaders(w, shellCSP())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	shellTmpl.Execute(w, map[string]any{
		"Title": title,
		"Logo":  template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(stelarLogoSVG)),
		"Src":   "/site/" + canonical + "/page?key=" + url.QueryEscape(r.URL.Query().Get("key")),
	})
}

// serveSitePage serves the agent's HTML for the iframe. Browsers tag the request Sec-Fetch-Dest: iframe; opening it
// directly (document) is refused so the page is never seen without the bar. Non-browser clients send no header.
func serveSitePage(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Sec-Fetch-Dest") == "document" {
		notFound(w)
		return
	}
	page, _, ok := lookupSite(w, r)
	if !ok {
		return
	}
	siteHeaders(w, siteCSP())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(page))
}
