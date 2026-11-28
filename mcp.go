package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCP server at /mcp (streamable HTTP). Every tool proxies to the REST API in-process, so validation,
// evidence rules and permissions are identical. MCP calls always run with the agent role:
// agents can research, write data and make assessments, but approvals stay with humans.

type mcpTool struct {
	name, desc, method, path string
	props                    map[string]any
	required                 []string
}

func str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
func num(d string) map[string]any { return map[string]any{"type": "number", "description": d} }
func boo(d string) map[string]any { return map[string]any{"type": "boolean", "description": d} }
func obj(d string) map[string]any { return map[string]any{"type": "object", "description": d} }
func arr(d string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": d, "items": items}
}
func enum(d string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "description": d, "enum": vals}
}

var statusEnum = []string{"discovered", "researching", "qualified", "ready", "contacted", "replied", "meeting", "proposal", "won", "lost"}

func tools() []mcpTool {
	id := num("record id")
	companyID := num("company id")
	evidence := arr("supporting evidence; at least one", map[string]any{"type": "object", "properties": map[string]any{
		"source_url": str("public URL of the evidence"), "note": str("what this source shows")}, "required": []string{"source_url"}})
	dims := map[string]any{"type": "object", "description": "0–100 per dimension; server computes the weighted score",
		"properties": map[string]any{}, "required": dimensionKeys}
	for _, k := range dimensionKeys {
		dims["properties"].(map[string]any)[k] = num(k)
	}
	return []mcpTool{
		{"get_overview", "Platform totals, pipeline counts and charts data.", "GET", "/api/stats", map[string]any{}, nil},
		{"get_settings", "Scoring weights, priority thresholds, discovery config, valid service and publication categories.", "GET", "/api/settings", map[string]any{}, nil},

		{"search_companies", "Search/filter companies sorted by lead score.", "GET", "/api/companies", map[string]any{
			"q": str("name or domain"), "status": enum("pipeline status", statusEnum...), "industry": str(""), "country": str(""),
			"size": str("size class"), "priority": enum("", "high", "medium", "low"), "category": str("service category"),
			"min_score": num(""), "source": enum("discovery engine", "publication", "website", "demand"),
			"prospects": enum("1 = only prospects", "1"), "limit": num("max rows (default 500)")}, nil},
		{"get_company", "Full company profile: facts, signals, publications, websites, opportunities, contacts, outreach.", "GET", "/api/companies/{id}",
			map[string]any{"id": id}, []string{"id"}},
		{"create_company", "Add a company. Deduplicated by website domain (returns the existing record if it exists).", "POST", "/api/companies", map[string]any{
			"name": str(""), "website": str("homepage URL (dedup key)"), "industry": str(""), "country": str(""), "city": str(""),
			"description": str(""), "size_class": str("e.g. micro, SME, mid-market, enterprise")}, []string{"name"}},
		{"update_company", "Update pipeline status or profile fields of a company.", "PATCH", "/api/companies/{id}", map[string]any{
			"id": id, "status": enum("", statusEnum...), "name": str(""), "industry": str(""), "country": str(""), "city": str(""),
			"description": str(""), "size_class": str("")}, []string{"id"}},
		{"add_company_fact", "Record one sourced enrichment data point (employees, revenue, founded, linkedin, ...). Never record unsourced numbers.", "POST", "/api/companies/{id}/facts", map[string]any{
			"id": companyID, "key": str("e.g. employees, revenue_estimate, founded, linkedin"), "value": str(""),
			"verified": boo("true only if stated by an authoritative source; estimates = false"), "confidence": num("0–1"),
			"source_url": str("where this was found")}, []string{"id", "key", "value", "source_url"}},

		{"list_signals", "List demand signals.", "GET", "/api/signals", map[string]any{
			"kind": enum("", "direct", "indirect"), "type": str(""), "company_id": companyID, "q": str("")}, nil},
		{"add_signal", "Record a demand signal (hiring designers, tenders, rebranding, expansion...). Must cite the source.", "POST", "/api/signals", map[string]any{
			"company_id": companyID, "kind": enum("direct = explicitly seeking the service; indirect = business event implying need", "direct", "indirect"),
			"type":  str("snake_case, e.g. hiring_designer, tender, website_redesign_rfp, rebrand, expansion, fundraising, new_reporting_requirement"),
			"title": str("one line"), "evidence": str("what the source actually says (quote/paraphrase, no speculation)"),
			"source_url": str(""), "signal_date": str("YYYY-MM-DD of the source"), "confidence": num("0–1")},
			[]string{"company_id", "kind", "type", "title", "evidence", "source_url"}},

		{"list_publications", "List discovered publications (PDFs).", "GET", "/api/publications", map[string]any{
			"status": enum("", "pending", "processing", "processed", "failed", "duplicate"), "category": str(""),
			"company_id": companyID, "year": num(""), "q": str(""), "unassigned": enum("1 = processed but no company yet", "1")}, nil},
		{"add_publication", "Queue a public PDF URL (annual report, sustainability report, company profile...) for download and analysis.", "POST", "/api/publications", map[string]any{
			"url": str("direct PDF URL"), "company_id": companyID, "title": str(""), "category": str("see get_settings publication_categories"),
			"year": num("publication year")}, []string{"url"}},
		{"get_publication", "Publication metadata, first-pages text, design analyses, and the company's other editions (history).", "GET", "/api/publications/{id}",
			map[string]any{"id": id}, []string{"id"}},
		{"update_publication", "Correct a publication: assign company, fix category/year/title.", "PATCH", "/api/publications/{id}", map[string]any{
			"id": id, "company_id": companyID, "category": str(""), "year": num(""), "title": str("")}, []string{"id"}},
		{"add_publication_analysis", "Store a design evaluation of a publication. Look at cover AND internal pages (get_publication_pages) first.", "POST", "/api/publications/{id}/analyses", map[string]any{
			"id": id, "overall_score": num("0–100 design quality"),
			"scores": obj("0–100 each: typography, layout, visual_hierarchy, data_visualization, image_quality, editorial, branding, consistency"),
			"page_findings": arr("specific findings", map[string]any{"type": "object", "properties": map[string]any{
				"page": num(""), "issue": str(""), "evidence": str("what is visible on the page"), "severity": enum("", "low", "medium", "high")}}),
			"model": str("model name")}, []string{"id", "overall_score", "page_findings"}},
		{"run_publication_discovery", "Start a search-API discovery run (needs BRAVE_API_KEY on the server). Omitted fields use saved config.", "POST", "/api/discovery/publications", map[string]any{
			"categories": arr("", str("")), "languages": arr("en, id", str("")), "years": arr("", num("")),
			"keywords": arr("extra terms per query, e.g. Tbk, bank, mining", str("")), "max_queries": num("≤100")}, nil},
		{"list_discovery_runs", "Recent discovery runs and their results.", "GET", "/api/discovery/runs", map[string]any{}, nil},

		{"list_websites", "List websites with their latest audit score.", "GET", "/api/websites", map[string]any{
			"status": enum("", "pending", "auditing", "audited", "failed"), "company_id": companyID, "max_score": num("only scores ≤ this"), "q": str("")}, nil},
		{"add_website", "Queue a company website for audit (company created by domain if needed).", "POST", "/api/websites", map[string]any{
			"url": str("homepage"), "company_id": companyID, "name": str("company name if new")}, []string{"url"}},
		{"get_website", "Website details with audit history (measured data, scores) and stored screenshots.", "GET", "/api/websites/{id}", map[string]any{"id": id}, []string{"id"}},
		{"save_website_screenshot", "Attach a screenshot to a website: give file_path (local file, stdio mode), a public image_url, or image_base64. png/jpeg/webp/gif ≤10 MB.", "POST", "/api/websites/{id}/screenshots", map[string]any{
			"id": num("website id (add_website first)"), "file_path": str("path to a local image file — stdio mode only (the local proxy uploads it)"),
			"image_url": str("public URL of the image"), "image_base64": str("base64 or data: URL (small images only)"),
			"page_url": str("page the screenshot shows"), "viewport": enum("", "desktop", "mobile", "tablet", "other"),
			"label": str("what it shows, e.g. 'homepage hero', 'mobile nav overflow'"), "note": str("observation tied to this image")}, []string{"id"}},
		{"add_website_analysis", "Attach an analysis. source=ai for visual/UX judgement (no measured data allowed); tool sources (lighthouse, axe) for measurements.", "POST", "/api/websites/{id}/analyses", map[string]any{
			"id": id, "source": str("ai | lighthouse | axe | manual"), "overall_score": num("0–100"),
			"scores":   obj("0–100: visual_design, ux, responsiveness, accessibility, performance, business_effectiveness"),
			"measured": obj("raw tool output (tool sources only)"), "ai_findings": arr("findings", obj("{area, issue, evidence, recommendation}")),
			"screenshots": arr("screenshot URLs", str("")), "model": str("")}, []string{"id", "source"}},

		{"get_site", "Get a company's redesign-site state: saved brief, public link (with key), version history. With include_html (or a version) also returns that version's HTML so you can iterate on it.", "GET", "/api/companies/{id}/site", map[string]any{
			"id": companyID, "include_html": boo("return the HTML of the current version"), "version": num("return the HTML of this version")}, []string{"id"}},
		{"save_site_brief", "Save the design brief for a company's redesign site (what the page should look like). Use it when the user describes the redesign in chat; the dashboard Site tab edits the same brief.", "PUT", "/api/companies/{id}/site/brief", map[string]any{
			"id": companyID, "brief": str("goal, audience, tone, colours/brand, sections, must-keep content, references (markdown, ≤20000 chars)")}, []string{"id", "brief"}},
		{"set_site_address", "Change the public address (slug) of a company's redesign site, e.g. slug 'kedawungsetia' → dev.stelarlab.co/site/kedawungsetia?key=…. Lowercase letters, digits and single hyphens, 3–60 chars. The old address keeps working and redirects, so links already sent stay valid. Returns the new url — update any outreach draft that contains the old link.", "PUT", "/api/companies/{id}/site/slug", map[string]any{
			"id": companyID, "slug": str("new address, e.g. kedawungsetia")}, []string{"id", "slug"}},
		{"publish_site", "Publish a one-page redesign concept as a new version, served at dev.stelarlab.co/site/{company}?key=… (link returned). html must be a complete self-contained document; with the stdio proxy you can pass file_path instead of html. Read warnings in the result and fix them.", "POST", "/api/companies/{id}/site/publish", map[string]any{
			"id": companyID, "html": str("complete HTML document, ≤1 MB, inline CSS/JS only"), "file_path": str("path to a local .html file — stdio mode only"),
			"note": str("what changed in this version"), "slug": str("optional: also change the public address (see set_site_address)")}, []string{"id"}},
		{"list_opportunities", "List opportunity assessments (latest per company+category by default).", "GET", "/api/opportunities", map[string]any{
			"review_status": enum("", "pending", "accepted", "rejected"), "category": str(""), "priority": enum("", "high", "medium", "low"),
			"company_id": companyID, "min_score": num(""), "all": enum("1 = include superseded history", "1")}, nil},
		{"add_opportunity", "Record an evidence-backed opportunity assessment (your decision). Separate observed facts from inferences. A poor design alone is not buying intent.", "POST", "/api/opportunities", map[string]any{
			"company_id": companyID, "service_category": enum("", serviceCategories...), "dimensions": dims,
			"assessment": map[string]any{"type": "object", "required": []string{"need", "facts", "evidence"}, "properties": map[string]any{
				"need": str("identified business need"), "recommended_service": str(""),
				"facts": arr("observed, verifiable facts", str("")), "inferences": arr("your reasoning — not facts", str("")),
				"evidence": evidence, "decision_maker": str("role to approach"), "approach": str("suggested outreach angle"),
				"risks": arr("objections/risks", str("")), "commercial_potential": str(""), "timing": str("why now"),
				"confidence": enum("", "low", "medium", "high")}}},
			[]string{"company_id", "service_category", "dimensions", "assessment"}},

		{"list_contacts", "List contacts.", "GET", "/api/contacts", map[string]any{"company_id": companyID, "q": str("")}, nil},
		{"add_contact", "Add a publicly listed professional contact. Never guess emails.", "POST", "/api/contacts", map[string]any{
			"company_id": companyID, "name": str(""), "role": str(""), "email": str("only if publicly listed"), "linkedin": str(""),
			"verified": boo(""), "source_url": str("where it is publicly listed")}, []string{"company_id", "source_url"}},

		{"list_outreach", "List outreach messages.", "GET", "/api/outreach", map[string]any{
			"status": enum("", "draft", "approved", "sent", "replied"), "company_id": companyID, "due": enum("1 = follow-ups due", "1")}, nil},
		{"draft_outreach", "Create a personalized email draft. Reference real observations only. A human approves and sends.", "POST", "/api/outreach", map[string]any{
			"company_id": companyID, "contact_id": num(""), "subject": str(""), "body": str(""), "follow_up_at": str("YYYY-MM-DD"),
			"notes": str("rationale, follow-up suggestions")}, []string{"company_id", "subject", "body"}},
		{"update_outreach_draft", "Edit an outreach draft (drafts only).", "PATCH", "/api/outreach/{id}", map[string]any{
			"id": id, "subject": str(""), "body": str(""), "notes": str(""), "follow_up_at": str("YYYY-MM-DD")}, []string{"id"}},
	}
}

const mcpInstructions = `Okane lead-intelligence platform. You can discover companies, record publications, websites,
demand signals, sourced company facts, contacts, opportunity assessments and outreach drafts.
Rules: every signal, fact, contact and opportunity needs a public source URL. Keep observed facts separate from
inferences. Poor design is not proof of buying intent — combine it with commercial signals. Never fabricate
contacts, revenue or employee counts. You cannot approve or send outreach, review opportunities or change
settings: those need a human in the dashboard. To evaluate a publication's design, call get_publication_pages
for the cover and several internal pages, then add_publication_analysis. To record how a website looks, take
screenshots with your own browser tools and attach them with save_website_screenshot, then add_website_analysis with
source=ai and the screenshot ids in "screenshots". Base visual claims only on what the images show.

Redesign sites: to show a prospect a redesign, build ONE self-contained HTML page and publish it with publish_site. Brief:
use the saved one (get_site), else the user's prompt (store it with save_site_brief), else derive it from get_company /
get_website (audit findings, screenshots, publications). Page rules: complete document with <html lang>, <title> and a
viewport meta; responsive (phone first); inline CSS, small inline JS at most (no external scripts, no forms, no iframes,
no network calls, no localStorage/cookies; Google Fonts are allowed); semantic landmarks, good contrast, alt text;
images only as https:// or data: URLs; external links need target="_blank" rel="noopener". Use only facts already in the company record: never invent clients, numbers, testimonials, awards or
quotes — use clearly marked placeholder copy instead. End with a small footer "Design concept — not the company's
official website". A black "Made with love by Stelar" bar is added above every page automatically: don't add your own and
don't reserve space for it (the page renders in a frame below it). Always read the "warnings" in the publish result and
fix them in a new version. Publishing goes live immediately at the returned url; only a human can unpublish or
rotate the key. The address defaults to the company name; change it with set_site_address (or slug on publish_site) —
the old address redirects, but update the link in any outreach draft that uses it.`

func mcpHandler(api http.Handler) http.Handler {
	server := newMCPServer(api, false)
	// JSON responses instead of SSE streams: survives proxies/CDNs that buffer event streams.
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{JSONResponse: true})
}

// runStdio serves the same tools over stdin/stdout for clients that only launch local processes
// (Claude Desktop, Cursor, Zed, ...). Tool calls are forwarded to a running API with the agent token,
// so the remote server still enforces auth and permissions.
func runStdio() {
	tok := os.Getenv("OKANE_AGENT_TOKEN")
	if tok == "" {
		tok = os.Getenv("AGENT_TOKEN")
	}
	if tok == "" {
		log.Fatal("set OKANE_AGENT_TOKEN (the backend's AGENT_TOKEN)")
	}
	target, err := url.Parse(env("OKANE_API_URL", "http://localhost:8090"))
	if err != nil || target.Host == "" {
		log.Fatal("OKANE_API_URL must be like http://localhost:8090")
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	direct := proxy.Director
	proxy.Director = func(r *http.Request) {
		direct(r)
		r.Host = target.Host
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	if err := newMCPServer(proxy, true).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}

// local = stdio proxy running on the agent's machine (may read local files for uploads).
func newMCPServer(api http.Handler, local bool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "okane", Version: "0.1.0"}, &mcp.ServerOptions{Instructions: mcpInstructions})
	for _, t := range tools() {
		schema := map[string]any{"type": "object", "properties": t.props}
		if len(t.required) > 0 {
			schema["required"] = t.required
		}
		server.AddTool(&mcp.Tool{Name: t.name, Description: t.desc, InputSchema: schema}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := map[string]any{}
			if len(req.Params.Arguments) > 0 {
				d := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
				d.UseNumber()
				if err := d.Decode(&args); err != nil {
					return errResult("arguments must be a JSON object"), nil
				}
			}
			if p, ok := args["file_path"].(string); ok && p != "" {
				if !local {
					return errResult("file_path only works with the local stdio proxy (okane mcp-stdio); over HTTP send the content inline (image_url/image_base64, or html)"), nil
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return errResult("cannot read file_path: " + err.Error()), nil
				}
				if t.name == "publish_site" {
					if len(b) > maxSiteHTML {
						return errResult("file larger than 1 MB"), nil
					}
					args["html"] = string(b)
				} else {
					if len(b) > maxImageBytes {
						return errResult("file larger than 10 MB"), nil
					}
					args["image_base64"] = base64.StdEncoding.EncodeToString(b)
					if args["page_url"] == nil {
						args["page_url"] = "file:" + filepath.Base(p)
					}
				}
			}
			delete(args, "file_path")
			status, body, _ := callAPI(ctx, api, t.method, t.path, args, clientName(req))
			if status >= 400 {
				return errResult(fmt.Sprintf("HTTP %d: %s", status, body)), nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
		})
	}

	server.AddTool(&mcp.Tool{
		Name:        "get_publication_pages",
		Description: "Render publication pages as images for visual design review (max 6 per call). Include internal pages, not only the cover.",
		InputSchema: map[string]any{"type": "object", "required": []string{"id", "pages"}, "properties": map[string]any{
			"id": num("publication id"), "pages": arr("1-based page numbers", num("")), "width": num("px, default 1000")}},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			ID    int64 `json:"id"`
			Pages []int `json:"pages"`
			Width int   `json:"width"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &in); err != nil || len(in.Pages) == 0 {
			return errResult("id and pages required"), nil
		}
		if in.Width == 0 {
			in.Width = 1000
		}
		res := &mcp.CallToolResult{}
		for _, p := range in.Pages[:min(len(in.Pages), 6)] {
			status, body, ctype := callAPI(ctx, api, "GET", fmt.Sprintf("/api/publications/%d/pages/%d?w=%d", in.ID, p, in.Width), nil, clientName(req))
			if status >= 400 || !strings.HasPrefix(ctype, "image/") {
				return errResult(fmt.Sprintf("page %d: HTTP %d: %s", p, status, body)), nil
			}
			res.Content = append(res.Content, &mcp.TextContent{Text: fmt.Sprintf("Page %d:", p)}, &mcp.ImageContent{Data: body, MIMEType: "image/png"})
		}
		return res, nil
	})

	server.AddTool(&mcp.Tool{
		Name:        "get_website_screenshot",
		Description: "Return a stored website screenshot as an image (ids from get_website).",
		InputSchema: map[string]any{"type": "object", "required": []string{"screenshot_id"}, "properties": map[string]any{
			"screenshot_id": num("screenshot id")}},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in struct {
			ID int64 `json:"screenshot_id"`
		}
		json.Unmarshal(req.Params.Arguments, &in)
		return withImage(ctx, api, req, []byte(fmt.Sprintf(`{"id":%d}`, in.ID)))
	})

	return server
}

// withImage returns the screenshot JSON plus the image itself so a vision model can look at it.
func withImage(ctx context.Context, api http.Handler, req *mcp.CallToolRequest, meta []byte) (*mcp.CallToolResult, error) {
	var row struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(meta, &row)
	status, img, ctype := callAPI(ctx, api, "GET", fmt.Sprintf("/api/screenshots/%d/image", row.ID), nil, clientName(req))
	if status >= 400 || !strings.HasPrefix(ctype, "image/") {
		return errResult(fmt.Sprintf("screenshot %d: HTTP %d: %s", row.ID, status, img)), nil
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(meta)}, &mcp.ImageContent{Data: img, MIMEType: ctype}}}, nil
}

// callAPI runs a request against the REST mux in-process as the agent role.
// {name} placeholders in path come from args; remaining args become query (GET) or JSON body.
func callAPI(ctx context.Context, api http.Handler, method, path string, args map[string]any, actorName string) (int, []byte, string) {
	for k, v := range args {
		if ph := "{" + k + "}"; strings.Contains(path, ph) {
			path = strings.ReplaceAll(path, ph, url.PathEscape(fmt.Sprint(v)))
			delete(args, k)
		}
	}
	var body io.Reader
	if method == "GET" {
		q := url.Values{}
		for k, v := range args {
			q.Set(k, fmt.Sprint(v))
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
	} else {
		b, _ := json.Marshal(args)
		body = bytes.NewReader(b)
	}
	req := httptest.NewRequestWithContext(context.WithValue(ctx, ctxKey{}, "agent"), method, path, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Actor", actorName)
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes(), rec.Header().Get("Content-Type")
}

func clientName(req *mcp.CallToolRequest) string {
	if req.Session != nil {
		if p := req.Session.InitializeParams(); p != nil && p.ClientInfo != nil {
			return "mcp:" + p.ClientInfo.Name
		}
	}
	return "mcp"
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}
