package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/temoto/robotstxt"
)

const (
	userAgent   = "OkaneBot/0.1 (B2B research; respects robots.txt)"
	maxPDFBytes = 200 << 20
)

// httpClient is used for every outbound fetch of agent/search-supplied URLs; safeDial blocks private addresses.
var httpClient = &http.Client{Timeout: 3 * time.Minute, Transport: func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = safeDial
	t.Proxy = nil
	return t
}()}

const publicationSelect = `SELECT p.id, p.company_id, c.name AS company_name, p.url, p.sha256, p.title, p.category, p.year,
	p.page_count, p.status, p.error, p.duplicate_of, p.source_query, p.search_title, p.snippet, p.size_bytes, p.meta,
	p.discovered_at, p.processed_at, a.overall_score AS design_score, a.created_at AS analyzed_at
	FROM publications p LEFT JOIN companies c ON c.id = p.company_id
	LEFT JOIN LATERAL (SELECT overall_score, created_at FROM publication_analyses
		WHERE publication_id = p.id ORDER BY created_at DESC LIMIT 1) a ON true`

// ---- handlers ----

func listPublications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f filter
	f.add("p.status = $?", q.Get("status"))
	f.add("p.category = $?", q.Get("category"))
	f.add("p.company_id = $?::bigint", q.Get("company_id"))
	f.add("p.year = $?::int", q.Get("year"))
	f.add("(p.title ILIKE '%' || $? || '%' OR p.url ILIKE '%' || $? || '%' OR c.name ILIKE '%' || $? || '%')", q.Get("q"))
	if q.Get("unassigned") == "1" {
		f.where = append(f.where, "p.company_id IS NULL AND p.status = 'processed'")
	}
	listJSON(w, r, publicationSelect, f, "ORDER BY p.discovered_at DESC LIMIT 300")
}

type publicationInput struct {
	URL         string  `json:"url"`
	CompanyID   *int64  `json:"company_id"`
	Title       *string `json:"title"`
	Category    *string `json:"category"`
	Year        *int    `json:"year"`
	SourceQuery *string `json:"source_query"`
}

// createPublication queues a PDF URL for the worker. Same URL twice → existing row, 200.
func createPublication(w http.ResponseWriter, r *http.Request) {
	var in publicationInput
	if !decode(w, r, &in) {
		return
	}
	if !isHTTPURL(in.URL) {
		fail(w, 400, "url must be an http(s) URL")
		return
	}
	id, inserted, err := queuePublication(r.Context(), in, nil)
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := oneJSON(r.Context(), publicationSelect+" WHERE p.id = $1", id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	code := 200
	if inserted {
		code = 201
	}
	writeJSON(w, code, map[string]any{"publication": out, "duplicate": !inserted})
}

func queuePublication(ctx context.Context, in publicationInput, snippet *string) (id int64, inserted bool, err error) {
	err = db.QueryRow(ctx, `INSERT INTO publications (url, company_id, title, category, year, source_query, snippet, search_title)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $3) ON CONFLICT (url) DO NOTHING RETURNING id`,
		in.URL, in.CompanyID, in.Title, in.Category, in.Year, in.SourceQuery, snippet).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = db.QueryRow(ctx, `SELECT id FROM publications WHERE url = $1`, in.URL).Scan(&id)
		return id, false, err
	}
	return id, err == nil, err
}

func getPublication(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	pub, err := oneJSON(ctx, publicationSelect+" WHERE p.id = $1", id)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var excerpt *string
	db.QueryRow(ctx, `SELECT text_excerpt FROM publications WHERE id = $1`, id).Scan(&excerpt)
	analyses, err := queryJSON(ctx, `SELECT * FROM publication_analyses WHERE publication_id = $1 ORDER BY created_at DESC`, id)
	// Other editions from the same company → publication history.
	history, _ := queryJSON(ctx, publicationSelect+` WHERE p.company_id = (SELECT company_id FROM publications WHERE id = $1)
		AND p.status = 'processed' ORDER BY p.category, p.year DESC NULLS LAST`, id)
	respond(w, map[string]any{"publication": pub, "text_excerpt": excerpt, "analyses": analyses, "history": history}, err)
}

// updatePublication = manual correction (assign company, fix category/year/title).
func updatePublication(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID *int64  `json:"company_id"`
		Category  *string `json:"category"`
		Year      *int    `json:"year"`
		Title     *string `json:"title"`
	}
	if !decode(w, r, &in) {
		return
	}
	tag, err := db.Exec(r.Context(), `UPDATE publications SET company_id = coalesce($1, company_id),
		category = coalesce($2, category), year = coalesce($3, year), title = coalesce($4, title) WHERE id = $5`,
		in.CompanyID, in.Category, in.Year, in.Title, pathID(r))
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		respond(w, nil, err)
		return
	}
	out, err := oneJSON(r.Context(), publicationSelect+" WHERE p.id = $1", pathID(r))
	respond(w, out, err)
}

func createPublicationAnalysis(w http.ResponseWriter, r *http.Request) {
	var in struct {
		OverallScore *int            `json:"overall_score"`
		Scores       json.RawMessage `json:"scores"`
		PageFindings json.RawMessage `json:"page_findings"`
		Model        string          `json:"model"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.OverallScore == nil || len(in.PageFindings) == 0 || string(in.PageFindings) == "[]" {
		fail(w, 400, "overall_score and non-empty page_findings ([{page, issue, evidence}]) required — judge internal pages, not just the cover")
		return
	}
	out, err := oneJSON(r.Context(), `INSERT INTO publication_analyses (publication_id, overall_score, scores, page_findings, model, created_by)
		VALUES ($1, $2, coalesce($3::jsonb, '{}'), $4::jsonb, NULLIF($5,''), $6) RETURNING *`,
		pathID(r), in.OverallScore, nullJSON(in.Scores), string(in.PageFindings), in.Model, actor(r))
	created(w, out, err)
}

func publicationFile(w http.ResponseWriter, r *http.Request) {
	file, _, err := publicationPDF(r.Context(), pathID(r))
	if err != nil {
		respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	http.ServeFile(w, r, file)
}

// publicationPage renders one page to PNG (cached on disk). ?w= width in px (default 1200, max 2000).
func publicationPage(w http.ResponseWriter, r *http.Request) {
	file, pages, err := publicationPDF(r.Context(), pathID(r))
	if err != nil {
		respond(w, nil, err)
		return
	}
	page, _ := strconv.Atoi(r.PathValue("page"))
	if page < 1 || page > pages {
		fail(w, 400, fmt.Sprintf("page must be 1..%d", pages))
		return
	}
	width, _ := strconv.Atoi(r.URL.Query().Get("w"))
	if width <= 0 || width > 2000 {
		width = 1200
	}
	png, err := renderPage(r.Context(), file, page, width)
	if err != nil {
		log.Println("render:", err)
		fail(w, 500, "render failed")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, png)
}

func publicationPDF(ctx context.Context, id int64) (string, int, error) {
	var sha *string
	var pages *int
	if err := db.QueryRow(ctx, `SELECT sha256, page_count FROM publications WHERE id = $1 AND status = 'processed'`, id).Scan(&sha, &pages); err != nil {
		return "", 0, err
	}
	if sha == nil || pages == nil {
		return "", 0, pgx.ErrNoRows
	}
	return filepath.Join(dataDir, "pdfs", *sha+".pdf"), *pages, nil
}

func renderPage(ctx context.Context, pdf string, page, width int) (string, error) {
	sha := strings.TrimSuffix(filepath.Base(pdf), ".pdf")
	out := filepath.Join(dataDir, "pages", fmt.Sprintf("%s-%d-%d", sha, page, width))
	if _, err := os.Stat(out + ".png"); err == nil {
		return out + ".png", nil
	}
	os.MkdirAll(filepath.Dir(out), 0o755)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	p := strconv.Itoa(page)
	if b, err := exec.CommandContext(ctx, "pdftoppm", "-f", p, "-l", p, "-scale-to-x", strconv.Itoa(width),
		"-scale-to-y", "-1", "-png", "-singlefile", pdf, out).CombinedOutput(); err != nil {
		return "", fmt.Errorf("pdftoppm: %v: %s", err, b)
	}
	return out + ".png", nil
}

// ---- worker: publications table is the queue ----

func publicationWorker(ctx context.Context) {
	db.Exec(ctx, `UPDATE publications SET status = 'pending' WHERE status = 'processing'`) // crashed mid-job
	for {
		if !processNextPublication(ctx) {
			time.Sleep(5 * time.Second)
		}
	}
}

type pubJob struct {
	ID                 int64
	URL                string
	CompanyID          *int64
	Title, SearchTitle string
	Category           *string
	Year               *int
}

func processNextPublication(ctx context.Context) bool {
	var j pubJob
	err := db.QueryRow(ctx, `UPDATE publications SET status = 'processing' WHERE id = (
		SELECT id FROM publications WHERE status = 'pending' ORDER BY discovered_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, url, company_id, coalesce(title, ''), coalesce(search_title, ''), category, year`).
		Scan(&j.ID, &j.URL, &j.CompanyID, &j.Title, &j.SearchTitle, &j.Category, &j.Year)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Println("publication queue:", err)
		}
		return false
	}
	if err := processPDF(ctx, j); err != nil {
		log.Printf("publication %d: %v", j.ID, err)
		db.Exec(ctx, `UPDATE publications SET status = 'failed', error = $2, processed_at = now() WHERE id = $1`, j.ID, err.Error())
	}
	return true
}

func processPDF(ctx context.Context, j pubJob) error {
	u, err := url.Parse(j.URL)
	if err != nil {
		return err
	}
	if !robotsAllowed(ctx, u) {
		return errors.New("disallowed by robots.txt")
	}
	tmp, sha, size, err := downloadPDF(ctx, j.URL)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)

	var dupID int64
	if db.QueryRow(ctx, `SELECT id FROM publications WHERE sha256 = $1`, sha).Scan(&dupID) == nil {
		_, err = db.Exec(ctx, `UPDATE publications SET status = 'duplicate', duplicate_of = $2, size_bytes = $3, processed_at = now()
			WHERE id = $1`, j.ID, dupID, size)
		return err
	}
	file := filepath.Join(dataDir, "pdfs", sha+".pdf")
	os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.Rename(tmp, file); err != nil {
		return err
	}

	meta, err := pdfInfo(ctx, file)
	if err != nil {
		return err
	}
	pages, _ := strconv.Atoi(meta["Pages"])
	text, _ := pdfText(ctx, file, 3)

	title := j.Title
	if title == "" {
		title = meta["Title"]
	}
	if len(strings.TrimSpace(title)) < 4 { // pdf titles are often junk like "untitled" or empty
		title = strings.TrimSuffix(path.Base(u.Path), ".pdf")
	}
	hay := strings.Join([]string{j.URL, title, j.SearchTitle, meta["Title"]}, " ")
	category, year := j.Category, j.Year
	if category == nil {
		c := detectCategory(hay, text)
		category = &c
	}
	if year == nil {
		if y := detectYear(hay, text, time.Now().Year()); y > 0 {
			year = &y
		}
	}
	companyID := j.CompanyID
	if companyID == nil {
		companyID, err = assignCompany(ctx, u, text)
		if err != nil {
			return err
		}
	}
	metaJSON, _ := json.Marshal(meta)
	_, err = db.Exec(ctx, `UPDATE publications SET status = 'processed', error = NULL, sha256 = $2, size_bytes = $3,
		page_count = $4, meta = $5, text_excerpt = $6, title = $7, category = $8, year = $9, company_id = $10,
		file_ref = $11, processed_at = now() WHERE id = $1`,
		j.ID, sha, size, pages, metaJSON, truncate(text, 6000), title, category, year, companyID, file)
	return err
}

func downloadPDF(ctx context.Context, rawURL string) (tmp, sha string, size int64, err error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", 0, fmt.Errorf("http %d", resp.StatusCode)
	}
	os.MkdirAll(filepath.Join(dataDir, "tmp"), 0o755)
	f, err := os.CreateTemp(filepath.Join(dataDir, "tmp"), "dl-*.pdf")
	if err != nil {
		return "", "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxPDFBytes+1))
	if err == nil && size > maxPDFBytes {
		err = errors.New("pdf larger than 200MB")
	}
	if err == nil {
		head := make([]byte, 5)
		f.ReadAt(head, 0)
		if string(head) != "%PDF-" {
			err = errors.New("not a PDF (login wall or HTML page?)")
		}
	}
	if err != nil {
		os.Remove(f.Name())
		return "", "", 0, err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), size, nil
}

func pdfInfo(ctx context.Context, file string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b, err := exec.CommandContext(ctx, "pdfinfo", file).Output()
	if err != nil {
		return nil, fmt.Errorf("pdfinfo: %w (damaged or encrypted PDF?)", err)
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m, nil
}

func pdfText(ctx context.Context, file string, lastPage int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b, err := exec.CommandContext(ctx, "pdftotext", "-f", "1", "-l", strconv.Itoa(lastPage), "-enc", "UTF-8", file, "-").Output()
	return string(bytes.ToValidUTF8(b, nil)), err
}

// ---- classification heuristics (AI can correct via PATCH) ----

var categoryRules = []struct {
	cat string
	kw  []string
}{
	{"sustainability_report", []string{"sustainability report", "sustainability-report", "laporan keberlanjutan", "laporan-keberlanjutan", "esg report", "sustainability_report"}},
	{"annual_report", []string{"annual report", "annual-report", "annual_report", "annualreport", "laporan tahunan", "laporan-tahunan", "integrated report"}},
	{"company_profile", []string{"company profile", "company-profile", "company_profile", "profil perusahaan", "compro"}},
	{"investor_presentation", []string{"investor presentation", "public expose", "paparan publik", "investor-presentation", "earnings presentation"}},
	{"white_paper", []string{"white paper", "whitepaper", "white-paper"}},
	{"research_report", []string{"research report", "technical report", "policy brief", "industry report", "laporan penelitian", "working paper"}},
	{"magazine", []string{"magazine", "majalah", "newsletter", "buletin", "bulletin"}},
	{"catalog", []string{"catalogue", "catalog", "katalog", "brochure", "brosur"}},
	{"book", []string{"isbn"}},
}

// detectCategory prefers keywords in URL/title; falls back to keyword frequency in the first pages.
func detectCategory(titleish, text string) string {
	best, bestN := "other", 0
	for _, src := range []string{strings.ToLower(titleish), strings.ToLower(text)} {
		for _, r := range categoryRules {
			n := 0
			for _, k := range r.kw {
				n += strings.Count(src, k)
			}
			if n > bestN {
				best, bestN = r.cat, n
			}
		}
		if bestN > 0 {
			return best
		}
	}
	return best
}

var yearRe = regexp.MustCompile(`20[0-4][0-9]`)

// detectYear: highest plausible year in URL/title, else most frequent in text.
func detectYear(titleish, text string, now int) int {
	years := func(s string) []int {
		var out []int
		for _, ix := range yearRe.FindAllStringIndex(s, -1) {
			if (ix[0] > 0 && isDigit(s[ix[0]-1])) || (ix[1] < len(s) && isDigit(s[ix[1]])) {
				continue // part of a longer number
			}
			if y, _ := strconv.Atoi(s[ix[0]:ix[1]]); y >= 2000 && y <= now+1 {
				out = append(out, y)
			}
		}
		return out
	}
	if ys := years(titleish); len(ys) > 0 {
		sort.Ints(ys)
		return ys[len(ys)-1]
	}
	counts := map[int]int{}
	best := 0
	for _, y := range years(text) {
		counts[y]++
		if counts[y] > counts[best] || (counts[y] == counts[best] && y > best) {
			best = y
		}
	}
	return best
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// Hosts that publish documents for many organizations: never auto-assign a company from their domain.
var aggregatorHosts = []string{"idx.co.id", "ojk.go.id", "issuu.com", "scribd.com", "yumpu.com", "docplayer.info",
	"docplayer.net", "researchgate.net", "academia.edu", "slideshare.net", "google.com", "googleusercontent.com",
	"dropbox.com", "amazonaws.com", "cloudfront.net", "windows.net", "googleapis.com", "github.io", "sec.gov",
	"annualreports.com", "readkong.com", "fliphtml5.com", "anyflip.com", "calameo.com"}

func isAggregator(host string) bool {
	for _, a := range aggregatorHosts {
		if host == a || strings.HasSuffix(host, "."+a) {
			return true
		}
	}
	return false
}

var companyNameRe = regexp.MustCompile(`\bPT\.?\s+[A-Z][A-Za-z0-9&.,'\- ]{2,60}?\s+(?:Tbk|\(Persero\)|Persero)\b`)

func guessCompanyName(text string) string {
	return strings.Join(strings.Fields(companyNameRe.FindString(text)), " ")
}

// assignCompany links a PDF to the company owning its domain (creating it if new). Aggregators stay unassigned.
func assignCompany(ctx context.Context, u *url.URL, text string) (*int64, error) {
	host := normalizeDomain(u.Host)
	if host == "" || isAggregator(host) {
		return nil, nil
	}
	name := guessCompanyName(text)
	if name == "" {
		name = host
	}
	c, _, err := upsertCompany(ctx, companyInput{Name: name, Website: u.Scheme + "://" + u.Host})
	if err != nil {
		return nil, err
	}
	return &c.ID, nil
}

// ---- robots.txt ----

var robotsCache sync.Map // scheme://host → *robotstxt.RobotsData (nil = allow)

func robotsAllowed(ctx context.Context, u *url.URL) bool {
	key := u.Scheme + "://" + u.Host
	v, ok := robotsCache.Load(key)
	if !ok {
		var data *robotstxt.RobotsData
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", key+"/robots.txt", nil)
		req.Header.Set("User-Agent", userAgent)
		if resp, err := httpClient.Do(req); err == nil {
			data, _ = robotstxt.FromResponse(resp)
			resp.Body.Close()
		}
		robotsCache.Store(key, data) // ponytail: never expires; restart to refresh
		v = data
	}
	data, _ := v.(*robotstxt.RobotsData)
	return data == nil || data.TestAgent(u.Path, "OkaneBot")
}

// ---- discovery (search API) ----

var categoryPhrases = map[string]map[string]string{
	"annual_report":         {"en": "Annual Report", "id": "Laporan Tahunan"},
	"sustainability_report": {"en": "Sustainability Report", "id": "Laporan Keberlanjutan"},
	"company_profile":       {"en": "Company Profile", "id": "Profil Perusahaan"},
	"investor_presentation": {"en": "Investor Presentation", "id": "Paparan Publik"},
	"white_paper":           {"en": "White Paper"},
	"research_report":       {"en": "Research Report", "id": "Laporan Penelitian"},
	"magazine":              {"en": "Magazine", "id": "Majalah"},
}

// buildQueries expands categories × languages × years × keywords into search queries, capped at max.
func buildQueries(d DiscoveryConfig) []string {
	var out []string
	kws := d.Keywords
	if len(kws) == 0 {
		kws = []string{""}
	}
	for _, cat := range d.Categories {
		for _, lang := range d.Languages {
			phrase, ok := categoryPhrases[cat][lang]
			if !ok {
				continue
			}
			years := d.Years
			if cat == "company_profile" || len(years) == 0 {
				years = []int{0}
			}
			for _, y := range years {
				q := phrase
				if y > 0 {
					q += " " + strconv.Itoa(y)
				}
				for _, kw := range kws {
					out = append(out, strings.TrimSpace(`filetype:pdf "`+q+`" `+kw))
					if len(out) >= d.MaxQueries {
						return out
					}
				}
			}
		}
	}
	return out
}

type searchResult struct {
	Title, URL, Description string
}

// braveSearch uses the Brave Search API (official, ToS-compliant). Key: BRAVE_API_KEY.
func braveSearch(ctx context.Context, q string, count int) ([]searchResult, error) {
	key := os.Getenv("BRAVE_API_KEY")
	if key == "" {
		return nil, errors.New("BRAVE_API_KEY not set — add it to backend/.env, or let an agent submit URLs via add_publication")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.search.brave.com/res/v1/web/search?"+
		url.Values{"q": {q}, "count": {strconv.Itoa(min(count, 20))}}.Encode(), nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", key)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return nil, fmt.Errorf("brave search http %d: %s", resp.StatusCode, b)
	}
	var body struct {
		Web struct {
			Results []searchResult `json:"results"`
		} `json:"web"`
	}
	err = json.NewDecoder(resp.Body).Decode(&body)
	return body.Web.Results, err
}

var runMu sync.Mutex // one discovery run at a time

func runDiscovery(ctx context.Context, trigger string, d DiscoveryConfig) (int64, error) {
	params, _ := json.Marshal(d)
	var runID int64
	if err := db.QueryRow(ctx, `INSERT INTO discovery_runs (kind, trigger, params) VALUES ('publications', $1, $2) RETURNING id`,
		trigger, params).Scan(&runID); err != nil {
		return 0, err
	}
	go func() {
		runMu.Lock()
		defer runMu.Unlock()
		queries := buildQueries(d)
		found, inserted := 0, 0
		var runErr error
		for i, q := range queries {
			if i > 0 {
				time.Sleep(1100 * time.Millisecond) // Brave free tier: 1 req/s
			}
			results, err := braveSearch(ctx, q, d.ResultsPerQuery)
			if err != nil {
				runErr = err
				break
			}
			for _, res := range results {
				if !strings.Contains(strings.ToLower(res.URL), ".pdf") || !isHTTPURL(res.URL) {
					continue
				}
				found++
				title, query := stripTags(res.Title), q
				snippet := stripTags(res.Description)
				if _, ins, err := queuePublication(ctx, publicationInput{URL: res.URL, Title: &title, SourceQuery: &query}, &snippet); err == nil && ins {
					inserted++
				}
			}
		}
		var errText *string
		if runErr != nil {
			s := runErr.Error()
			errText = &s
		}
		db.Exec(ctx, `UPDATE discovery_runs SET queries = $2, found = $3, inserted = $4, error = $5, finished_at = now() WHERE id = $1`,
			runID, len(queries), found, inserted, errText)
	}()
	return runID, nil
}

var tagRe = regexp.MustCompile(`<[^>]+>`)

func stripTags(s string) string { return strings.TrimSpace(tagRe.ReplaceAllString(s, "")) }

func runPublicationDiscovery(w http.ResponseWriter, r *http.Request) {
	cfg, err := getConfig(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	d := cfg.Discovery
	if r.ContentLength != 0 && !decode(w, r, &d) { // body overrides the saved discovery config
		return
	}
	d.MaxQueries = min(max(d.MaxQueries, 1), 100)
	trigger := "manual"
	if !isAdmin(r) {
		trigger = "agent"
	}
	id, err := runDiscovery(context.Background(), trigger, d)
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, 202, map[string]any{"run_id": id, "queries": buildQueries(d)})
}

func listRuns(w http.ResponseWriter, r *http.Request) {
	listJSON(w, r, `SELECT * FROM discovery_runs`, filter{}, "ORDER BY started_at DESC LIMIT 50")
}

// scheduler: recurring discovery + website re-audit (change monitoring).
func scheduler(ctx context.Context) {
	for ; ; time.Sleep(5 * time.Minute) {
		cfg, err := getConfig(ctx)
		if err != nil {
			continue
		}
		if cfg.Discovery.Enabled {
			var due bool
			db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM discovery_runs WHERE trigger = 'schedule'
				AND started_at > now() - make_interval(hours => $1))`, cfg.Discovery.FrequencyHours).Scan(&due)
			if due {
				runDiscovery(ctx, "schedule", cfg.Discovery)
			}
		}
		db.Exec(ctx, `DELETE FROM oauth_tokens WHERE expires_at < now()`)
		if cfg.Websites.ReauditDays > 0 {
			db.Exec(ctx, `UPDATE websites SET status = 'pending' WHERE status IN ('audited','failed')
				AND last_audit_at < now() - make_interval(days => $1)`, cfg.Websites.ReauditDays)
		}
	}
}

// ---- small shared helpers ----

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) { // don't cut a multibyte rune
		s = s[:len(s)-1]
	}
	return s
}

func nullJSON(b json.RawMessage) any {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return string(b)
}

func created(w http.ResponseWriter, out json.RawMessage, err error) {
	if err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, 201, out)
}
