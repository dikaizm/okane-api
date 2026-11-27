package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/html"
)

const websiteSelect = `SELECT w.id, w.company_id, c.name AS company_name, w.url, w.tech, w.status, w.error,
	w.last_audit_at, w.created_at, a.overall_score, a.scores, a.source AS analysis_source, a.created_at AS analyzed_at
	FROM websites w LEFT JOIN companies c ON c.id = w.company_id
	LEFT JOIN LATERAL (SELECT overall_score, scores, source, created_at FROM website_analyses
		WHERE website_id = w.id ORDER BY created_at DESC LIMIT 1) a ON true`

func listWebsites(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("w.status = $?", q.Get("status"))
	f.add("w.company_id = $?::bigint", q.Get("company_id"))
	f.add("a.overall_score <= $?::int", q.Get("max_score"))
	f.add("(w.url ILIKE '%' || $? || '%' OR c.name ILIKE '%' || $? || '%')", q.Get("q"))
	listJSON(w, r, websiteSelect, f, "ORDER BY a.overall_score ASC NULLS LAST, w.created_at DESC LIMIT 300")
}

// createWebsite queues a homepage for audit. Without company_id the company is found/created by domain.
func createWebsite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL       string `json:"url"`
		CompanyID *int64 `json:"company_id"`
		Name      string `json:"name"` // company name if it has to be created
	}
	if !decode(w, r, &in) {
		return
	}
	if !strings.Contains(in.URL, "://") {
		in.URL = "https://" + in.URL
	}
	u, err := url.Parse(in.URL)
	if err != nil || !isHTTPURL(in.URL) {
		fail(w, 400, "url must be a website address")
		return
	}
	home := u.Scheme + "://" + strings.ToLower(u.Host) + "/"
	ctx := r.Context()
	if in.CompanyID == nil {
		name := in.Name
		if name == "" {
			name = normalizeDomain(home)
		}
		c, _, err := upsertCompany(ctx, companyInput{Name: name, Website: home})
		if err != nil {
			respond(w, nil, err)
			return
		}
		in.CompanyID = &c.ID
	}
	var id int64
	err = db.QueryRow(ctx, `INSERT INTO websites (company_id, url) VALUES ($1, $2) ON CONFLICT (url) DO NOTHING RETURNING id`,
		in.CompanyID, home).Scan(&id)
	dup := errors.Is(err, pgx.ErrNoRows)
	if dup {
		err = db.QueryRow(ctx, `SELECT id FROM websites WHERE url = $1`, home).Scan(&id)
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := oneJSON(ctx, websiteSelect+" WHERE w.id = $1", id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	code := 201
	if dup {
		code = 200
	}
	writeJSON(w, code, map[string]any{"website": out, "duplicate": dup})
}

func getWebsite(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	site, err := oneJSON(ctx, websiteSelect+" WHERE w.id = $1", id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	analyses, err := queryJSON(ctx, `SELECT * FROM website_analyses WHERE website_id = $1 ORDER BY created_at DESC`, id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	shots, err := queryJSON(ctx, screenshotSelect+` WHERE s.website_id = $1 ORDER BY s.created_at DESC`, id)
	respond(w, map[string]any{"website": site, "analyses": analyses, "screenshots": shots}, err)
}

func reauditWebsite(w http.ResponseWriter, r *http.Request) {
	tag, err := db.Exec(r.Context(), `UPDATE websites SET status = 'pending', error = NULL WHERE id = $1`, pathID(r))
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	respond(w, map[string]string{"status": "pending"}, err)
}

// createWebsiteAnalysis accepts results from external engines (Lighthouse, axe, UI auditors, vision models).
// AI sources may not submit "measured" data: measurements must come from tools (spec §4.3).
func createWebsiteAnalysis(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Source       string          `json:"source"` // lighthouse | axe | ai | manual | ...
		OverallScore *int            `json:"overall_score"`
		Scores       json.RawMessage `json:"scores"`
		Measured     json.RawMessage `json:"measured"`
		AIFindings   json.RawMessage `json:"ai_findings"`
		Screenshots  json.RawMessage `json:"screenshots"`
		Model        string          `json:"model"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Source == "" || in.Source == "heuristic" {
		fail(w, 400, "source required (lighthouse, axe, ai, manual, ...)")
		return
	}
	if in.Source == "ai" && nullJSON(in.Measured) != nil && string(in.Measured) != "{}" {
		fail(w, 400, "source=ai cannot submit measured data; post tool measurements with the tool's source")
		return
	}
	out, err := oneJSON(r.Context(), `INSERT INTO website_analyses
		(website_id, source, overall_score, scores, measured, ai_findings, screenshots, model, created_by)
		VALUES ($1, $2, $3, coalesce($4::jsonb, '{}'), coalesce($5::jsonb, '{}'), coalesce($6::jsonb, '[]'),
		coalesce($7::jsonb, '[]'), NULLIF($8, ''), $9) RETURNING *`,
		pathID(r), in.Source, in.OverallScore, nullJSON(in.Scores), nullJSON(in.Measured), nullJSON(in.AIFindings),
		nullJSON(in.Screenshots), in.Model, actor(r))
	created(w, out, err)
}

// ---- worker ----

func websiteWorker(ctx context.Context) {
	db.Exec(ctx, `UPDATE websites SET status = 'pending' WHERE status = 'auditing'`)
	for {
		var id int64
		var site string
		err := db.QueryRow(ctx, `UPDATE websites SET status = 'auditing' WHERE id = (
			SELECT id FROM websites WHERE status = 'pending' ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id, url`).Scan(&id, &site)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				log.Println("website queue:", err)
			}
			time.Sleep(5 * time.Second)
			continue
		}
		a, err := auditSite(ctx, site)
		if err != nil {
			log.Printf("website %d: %v", id, err)
			db.Exec(ctx, `UPDATE websites SET status = 'failed', error = $2, last_audit_at = now() WHERE id = $1`, id, err.Error())
			continue
		}
		scores, overall := scoreAudit(a, time.Now().Year())
		measured, _ := json.Marshal(a)
		scoresJSON, _ := json.Marshal(scores)
		tech, _ := json.Marshal(map[string]any{"detected": a.Tech, "server": a.Server})
		db.Exec(ctx, `INSERT INTO website_analyses (website_id, source, overall_score, scores, measured, model, created_by)
			VALUES ($1, 'heuristic', $2, $3, $4, 'heuristic-v1', 'system:worker')`, id, overall, scoresJSON, measured)
		db.Exec(ctx, `UPDATE websites SET status = 'audited', error = NULL, tech = $2, last_audit_at = now() WHERE id = $1`, id, tech)
	}
}

// Audit holds only measured facts. Visual design / UX judgement is left to vision analyses.
type Audit struct {
	FinalURL        string       `json:"final_url"`
	Status          int          `json:"status"`
	HTTPS           bool         `json:"https"`
	TTFBms          int64        `json:"ttfb_ms"`
	TotalMs         int64        `json:"total_ms"`
	Bytes           int          `json:"html_bytes"`
	Server          string       `json:"server,omitempty"`
	Title           string       `json:"title"`
	MetaDescription string       `json:"meta_description"`
	Viewport        bool         `json:"viewport_meta"`
	Lang            string       `json:"lang"`
	H1              int          `json:"h1_count"`
	HeadingSkips    int          `json:"heading_level_skips"`
	Images          int          `json:"images"`
	ImagesNoAlt     int          `json:"images_missing_alt"`
	Inputs          int          `json:"form_inputs"`
	InputsNoLabel   int          `json:"inputs_missing_label"`
	Scripts         int          `json:"scripts"`
	Stylesheets     int          `json:"stylesheets"`
	ContactLink     bool         `json:"has_contact_link"`
	CopyrightYear   int          `json:"copyright_year,omitempty"`
	Tech            []string     `json:"tech"`
	LinksChecked    int          `json:"links_checked"`
	BrokenLinks     []brokenLink `json:"broken_links"`
}

type brokenLink struct {
	URL    string `json:"url"`
	Status int    `json:"status"`
}

func auditSite(ctx context.Context, site string) (*Audit, error) {
	u, err := url.Parse(site)
	if err != nil {
		return nil, err
	}
	if !robotsAllowed(ctx, u) {
		return nil, errors.New("disallowed by robots.txt")
	}
	a := &Audit{}
	var first time.Time
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotFirstResponseByte: func() { first = time.Now() },
	}), "GET", site, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, err
	}
	a.TotalMs = time.Since(start).Milliseconds()
	if !first.IsZero() {
		a.TTFBms = first.Sub(start).Milliseconds()
	}
	a.FinalURL, a.Status, a.Bytes = resp.Request.URL.String(), resp.StatusCode, len(body)
	a.HTTPS = resp.Request.URL.Scheme == "https"
	a.Server = strings.TrimSpace(resp.Header.Get("Server") + " " + resp.Header.Get("X-Powered-By"))
	if resp.StatusCode >= 400 {
		return a, nil // still a valid measurement: the homepage is broken
	}
	links := parseHTML(a, string(body), resp.Request.URL)
	a.Tech = detectTech(string(body), resp.Header)
	checkLinks(ctx, a, links)
	return a, nil
}

var copyrightRe = regexp.MustCompile(`(?i)(?:©|&copy;|copyright)\s*(?:\d{4}\s*[-–]\s*)?(20\d\d|19\d\d)`)

// parseHTML fills structural measurements and returns same-host links.
func parseHTML(a *Audit, src string, base *url.URL) []string {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return nil
	}
	labels := map[string]bool{}
	var inputIDs []string
	seen := map[string]bool{}
	var links []string
	lastLevel := 0
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			attr := func(k string) (string, bool) {
				for _, at := range n.Attr {
					if at.Key == k {
						return at.Val, true
					}
				}
				return "", false
			}
			switch n.Data {
			case "html":
				a.Lang, _ = attr("lang")
			case "title":
				if n.FirstChild != nil && a.Title == "" {
					a.Title = strings.TrimSpace(n.FirstChild.Data)
				}
			case "meta":
				name, _ := attr("name")
				content, _ := attr("content")
				switch strings.ToLower(name) {
				case "description":
					a.MetaDescription = content
				case "viewport":
					a.Viewport = true
				}
			case "h1", "h2", "h3", "h4", "h5", "h6":
				level := int(n.Data[1] - '0')
				if level == 1 {
					a.H1++
				}
				if lastLevel > 0 && level > lastLevel+1 {
					a.HeadingSkips++
				}
				lastLevel = level
			case "img":
				a.Images++
				if _, ok := attr("alt"); !ok { // alt="" is valid for decorative images
					a.ImagesNoAlt++
				}
			case "script":
				a.Scripts++
			case "link":
				if rel, _ := attr("rel"); strings.Contains(rel, "stylesheet") {
					a.Stylesheets++
				}
			case "label":
				if f, ok := attr("for"); ok {
					labels[f] = true
				}
			case "input", "select", "textarea":
				t, _ := attr("type")
				if t == "hidden" || t == "submit" || t == "button" {
					break
				}
				a.Inputs++
				_, aria := attr("aria-label")
				id, _ := attr("id")
				if !aria && !insideLabel(n) {
					inputIDs = append(inputIDs, id)
				}
			case "a":
				href, _ := attr("href")
				low := strings.ToLower(href)
				if strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") || strings.Contains(low, "contact") || strings.Contains(low, "kontak") || strings.Contains(low, "hubungi") {
					a.ContactLink = true
				}
				if ref, err := base.Parse(href); err == nil && ref.Host == base.Host && (ref.Scheme == "http" || ref.Scheme == "https") {
					ref.Fragment = ""
					if s := ref.String(); !seen[s] && s != base.String() {
						seen[s] = true
						links = append(links, s)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for _, id := range inputIDs {
		if id == "" || !labels[id] {
			a.InputsNoLabel++
		}
	}
	if m := copyrightRe.FindAllStringSubmatch(src, -1); len(m) > 0 {
		a.CopyrightYear, _ = strconv.Atoi(m[len(m)-1][1]) // footer = last occurrence
	}
	return links
}

func insideLabel(n *html.Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "label" {
			return true
		}
	}
	return false
}

var techSignatures = []struct{ name, needle string }{
	{"WordPress", "wp-content"}, {"Elementor", "elementor"}, {"WooCommerce", "woocommerce"},
	{"Wix", "wixstatic.com"}, {"Squarespace", "squarespace"}, {"Webflow", "webflow"},
	{"Shopify", "cdn.shopify.com"}, {"Joomla", "/media/jui/"}, {"Drupal", "drupal"},
	{"Next.js", "/_next/"}, {"Nuxt", "__nuxt"}, {"Gatsby", "___gatsby"}, {"Angular", "ng-version"},
	{"jQuery", "jquery"}, {"Bootstrap", "bootstrap"}, {"Tailwind", "tailwind"},
	{"Google Tag Manager", "googletagmanager.com"}, {"Google Analytics", "google-analytics.com"},
	{"Cloudflare", "cdn-cgi/"}, {"Flash", ".swf"},
}

var generatorRe = regexp.MustCompile(`(?i)<meta[^>]+name=["']generator["'][^>]+content=["']([^"']+)`)

func detectTech(src string, h http.Header) []string {
	low := strings.ToLower(src)
	out := []string{}
	for _, s := range techSignatures {
		if strings.Contains(low, strings.ToLower(s.needle)) {
			out = append(out, s.name)
		}
	}
	if m := generatorRe.FindStringSubmatch(src); m != nil {
		out = append(out, "generator: "+m[1])
	}
	if strings.Contains(strings.ToLower(h.Get("Server")), "cloudflare") && !contains(out, "Cloudflare") {
		out = append(out, "Cloudflare")
	}
	return out
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// checkLinks HEADs up to 15 same-host links (GET fallback) to find broken pages.
func checkLinks(ctx context.Context, a *Audit, links []string) {
	a.BrokenLinks = []brokenLink{}
	for _, l := range links[:min(len(links), 15)] {
		u, err := url.Parse(l)
		if err != nil || !robotsAllowed(ctx, u) {
			continue
		}
		status := 0
		for _, m := range []string{"HEAD", "GET"} {
			req, _ := http.NewRequestWithContext(ctx, m, l, nil)
			req.Header.Set("User-Agent", userAgent)
			resp, err := httpClient.Do(req)
			if err != nil {
				break
			}
			resp.Body.Close()
			status = resp.StatusCode
			if status != 405 && status != 403 {
				break
			}
		}
		a.LinksChecked++
		if status == 0 || status >= 400 {
			a.BrokenLinks = append(a.BrokenLinks, brokenLink{l, status})
		}
	}
}

// scoreAudit turns measurements into 0–100 scores for the dimensions we can measure without a browser.
// Visual design, UX and responsiveness need screenshot/vision analysis and are intentionally absent.
func scoreAudit(a *Audit, now int) (map[string]int, int) {
	clamp := func(v int) int { return max(0, min(100, v)) }
	if a.Status >= 400 {
		return map[string]int{"technical": 0}, 0
	}
	tech := 100
	if !a.HTTPS {
		tech -= 25
	}
	switch {
	case a.TTFBms > 1800:
		tech -= 30
	case a.TTFBms > 800:
		tech -= 15
	}
	if a.TotalMs > 4000 {
		tech -= 15
	}
	if a.Bytes > 1<<20 {
		tech -= 10
	}
	if a.Scripts > 30 {
		tech -= 10
	}
	tech -= min(40, 10*len(a.BrokenLinks))

	a11y := 100
	if a.Lang == "" {
		a11y -= 15
	}
	if a.Images > 0 {
		a11y -= 40 * a.ImagesNoAlt / a.Images
	}
	a11y -= min(20, 5*a.InputsNoLabel) + min(15, 5*a.HeadingSkips)
	if a.H1 == 0 {
		a11y -= 10
	}

	content := 100
	if a.Title == "" {
		content -= 30
	}
	if a.MetaDescription == "" {
		content -= 20
	}
	if !a.ContactLink {
		content -= 30
	}
	if !a.Viewport {
		content -= 20 // no viewport meta = almost certainly not mobile-friendly
	}

	s := map[string]int{"technical": clamp(tech), "accessibility_basic": clamp(a11y), "content_basics": clamp(content)}
	if a.CopyrightYear > 0 {
		s["freshness"] = clamp(100 - 25*max(0, now-a.CopyrightYear-1))
	}
	sum := 0
	for _, v := range s {
		sum += v
	}
	return s, sum / len(s)
}
