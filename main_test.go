package main

import (
	"bytes"
	"html/template"
	"image"
	"image/png"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNormalizeDomain(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.Acme.co.id/about": "acme.co.id",
		"acme.co.id":                   "acme.co.id",
		"http://acme.com:8080/x":       "acme.com",
		"  WWW.acme.com ":              "acme.com",
		"":                             "",
	} {
		if got := normalizeDomain(in); got != want {
			t.Errorf("normalizeDomain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestComputeScore(t *testing.T) {
	c := defaultConfig()
	all := func(v float64) map[string]float64 {
		m := map[string]float64{}
		for _, k := range dimensionKeys {
			m[k] = v
		}
		return m
	}
	if s, p := computeScore(all(80), c); s != 80 || p != "high" {
		t.Errorf("all 80 → %d %s", s, p)
	}
	if s, p := computeScore(all(50), c); s != 50 || p != "medium" {
		t.Errorf("all 50 → %d %s", s, p)
	}
	d := all(0)
	d["service_relevance"], d["demand_signal"] = 100, 100 // 50% of weight
	if s, p := computeScore(d, c); s != 50 || p != "medium" {
		t.Errorf("relevance+demand → %d %s", s, p)
	}
	c.Weights = map[string]float64{"demand_signal": 1}
	if s, _ := computeScore(d, c); s != 100 {
		t.Errorf("custom weights → %d", s)
	}
}

func TestDetectCategoryAndYear(t *testing.T) {
	cases := []struct {
		title, text, cat string
		year             int
	}{
		{"https://x.co.id/files/AR2024-final.pdf Laporan Tahunan 2024", "", "annual_report", 2024},
		{"Sustainability Report 2023-2024", "annual report annual report", "sustainability_report", 2024},
		{"download.pdf", "PT Foo Tbk\nCompany Profile\nEst. 1998, offices since 2019 2019 2021", "company_profile", 2019},
		{"doc.pdf", "nothing here 123456", "other", 0},
	}
	for _, c := range cases {
		if got := detectCategory(c.title, c.text); got != c.cat {
			t.Errorf("category(%q) = %s, want %s", c.title, got, c.cat)
		}
		if got := detectYear(c.title, c.text, 2026); got != c.year {
			t.Errorf("year(%q) = %d, want %d", c.title, got, c.year)
		}
	}
	if y := detectYear("Report 2031", "", 2026); y != 0 {
		t.Errorf("future year accepted: %d", y)
	}
}

func TestGuessCompanyName(t *testing.T) {
	if got := guessCompanyName("Laporan Tahunan\nPT  Bank Contoh   Indonesia Tbk\n2024"); got != "PT Bank Contoh Indonesia Tbk" {
		t.Errorf("got %q", got)
	}
	if got := guessCompanyName("no company"); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestBuildQueries(t *testing.T) {
	q := buildQueries(DiscoveryConfig{Categories: []string{"annual_report", "company_profile"}, Languages: []string{"en", "id"},
		Years: []int{2025}, Keywords: []string{"Tbk"}, MaxQueries: 10})
	want := []string{`filetype:pdf "Annual Report 2025" Tbk`, `filetype:pdf "Laporan Tahunan 2025" Tbk`,
		`filetype:pdf "Company Profile" Tbk`, `filetype:pdf "Profil Perusahaan" Tbk`}
	if len(q) != len(want) {
		t.Fatalf("got %v", q)
	}
	for i := range want {
		if q[i] != want[i] {
			t.Errorf("q[%d] = %s, want %s", i, q[i], want[i])
		}
	}
	if n := len(buildQueries(DiscoveryConfig{Categories: []string{"annual_report"}, Languages: []string{"en", "id"},
		Years: []int{2024, 2025, 2026}, MaxQueries: 2})); n != 2 {
		t.Errorf("cap ignored: %d", n)
	}
}

func TestIsAggregator(t *testing.T) {
	if !isAggregator("www.idx.co.id") || !isAggregator("idx.co.id") || isAggregator("notidx.co.id") {
		t.Error("aggregator matching wrong")
	}
}

func TestParseHTMLAndScore(t *testing.T) {
	src := `<html><head><title>Acme</title></head><body>
		<h1>A</h1><h3>skip</h3><img src=a.png><img src=b.png alt="">
		<label for=e>Email</label><input id=e><input id=x>
		<a href="/about">About</a><a href="mailto:hi@acme.com">mail</a><a href="https://other.com/">ext</a>
		<footer>© 2019 Acme</footer></body></html>`
	base, _ := url.Parse("https://acme.com/")
	a := &Audit{HTTPS: true, Status: 200}
	links := parseHTML(a, src, base)
	if a.Title != "Acme" || a.H1 != 1 || a.HeadingSkips != 1 || a.Images != 2 || a.ImagesNoAlt != 1 ||
		a.Inputs != 2 || a.InputsNoLabel != 1 || !a.ContactLink || a.CopyrightYear != 2019 || a.Lang != "" || a.Viewport {
		t.Errorf("audit = %+v", a)
	}
	if len(links) != 1 || links[0] != "https://acme.com/about" {
		t.Errorf("links = %v", links)
	}
	s, overall := scoreAudit(a, 2026)
	if s["freshness"] != 0 || s["accessibility_basic"] >= 100 || overall <= 0 || overall >= 100 {
		t.Errorf("scores = %v overall %d", s, overall)
	}
}

func TestOAuthRedirects(t *testing.T) {
	for u, want := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback":   true,
		"https://claude.com/api/mcp/auth_callback":  true,
		"http://localhost:3118/callback":            true,
		"http://127.0.0.1:9/cb":                     true,
		"https://evil.example/callback":             false,
		"http://evil.example/callback":              false,
		"https://claude.ai/api/mcp/auth_callback#x": false,
	} {
		if got := redirectAllowed(u); got != want {
			t.Errorf("redirectAllowed(%q) = %v", u, got)
		}
	}
	reg := []string{"http://localhost/callback", "https://claude.ai/api/mcp/auth_callback"}
	if !redirectMatches(reg, "http://localhost:51234/callback") || redirectMatches(reg, "http://localhost:1/other") ||
		!redirectMatches(reg, "https://claude.ai/api/mcp/auth_callback") || redirectMatches(reg, "https://claude.ai/api/mcp/auth_callback2") {
		t.Error("redirectMatches wrong")
	}
}

func TestSniffImageAndBlockedIP(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3)))
	png1x1 := buf.Bytes()
	if mime, w, h, err := sniffImage(png1x1); err != nil || mime != "image/png" || w != 2 || h != 3 {
		t.Errorf("png: %s %dx%d %v", mime, w, h, err)
	}
	if _, _, _, err := sniffImage([]byte("<html>not an image</html>")); err == nil {
		t.Error("html accepted as image")
	}
	for ip, want := range map[string]bool{"127.0.0.1": true, "10.1.2.3": true, "192.168.1.1": true, "169.254.169.254": true,
		"100.64.0.1": true, "::1": true, "0.0.0.0": true, "8.8.8.8": false, "116.212.75.62": false, "2606:4700::1111": false} {
		if got := blockedIP(net.ParseIP(ip)); got != want {
			t.Errorf("blockedIP(%s) = %v", ip, got)
		}
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"ABM Fujiya Berhad":             "abm-fujiya-berhad",
		"PT Bank Mandiri (Persero) Tbk": "pt-bank-mandiri-persero-tbk",
		"  Café  Ünïcode & Co.  ":       "cafe-unicode-co",
		"日本語":                           "",
		"!!!":                           "",
		"a--b__c":                       "a-b-c",
	} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if s := slugify(strings.Repeat("abcdefghi ", 20)); len(s) > 60 || strings.HasSuffix(s, "-") {
		t.Errorf("long slug = %q (%d)", s, len(s))
	}
}

func TestSiteKey(t *testing.T) {
	seen := map[string]bool{}
	counts := map[byte]int{}
	for i := 0; i < 20000; i++ {
		k := newSiteKey()
		if len(k) != 6 || strings.Trim(k, keyAlphabet) != "" {
			t.Fatalf("bad key %q", k)
		}
		seen[k] = true
		for j := 0; j < 6; j++ {
			counts[k[j]]++
		}
	}
	// 20000 draws from 36^6 ≈ 2.2e9 keys: expected duplicates ≈ n²/2N ≈ 0.09 (≈9% chance of one), so allow a few;
	// a weak generator would produce thousands.
	if len(seen) < 19996 {
		t.Errorf("only %d distinct keys in 20000 draws", len(seen))
	}
	for _, c := range keyAlphabet { // 120000 draws / 36 ≈ 3333 each (sd ≈ 57); a biased generator would drift far
		if n := counts[byte(c)]; n < 3050 || n > 3620 {
			t.Errorf("char %c drawn %d times (expected ~3333)", c, n)
		}
	}
}

func TestLintSiteHTML(t *testing.T) {
	good := `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>X</title>
		<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter"></head><body><script>document.title="x"</script></body></html>`
	if errs, warns := lintSiteHTML(good); len(errs) != 0 || len(warns) != 0 {
		t.Errorf("good page: errs=%v warns=%v", errs, warns)
	}
	for name, page := range map[string]string{
		"empty":        "  ",
		"fragment":     "<div>hi</div>",
		"ext script":   `<!doctype html><html><body><script src="https://cdn.example/x.js"></script></body></html>`,
		"meta refresh": `<!doctype html><html><head><meta http-equiv="refresh" content="0;url=https://evil.example"></head></html>`,
	} {
		if errs, _ := lintSiteHTML(page); len(errs) == 0 {
			t.Errorf("%s accepted", name)
		}
	}
	_, warns := lintSiteHTML(`<!doctype html><html><head><link rel="stylesheet" href="https://cdn.example/a.css"></head>
		<body><img src="http://x.example/a.png"><form action="/x"></form></body></html>`)
	joined := strings.Join(warns, "|")
	for _, want := range []string{"viewport", "<title>", "lang", "cdn.example", "http://", "<form>"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing warning about %q in %v", want, warns)
		}
	}
}

func TestIPGate(t *testing.T) {
	g := &ipGate{max: 3, window: time.Hour, fails: map[string][]time.Time{}}
	for i := 0; i < 3; i++ {
		if !g.allow("1.1.1.1") {
			t.Fatal("blocked too early")
		}
		g.fail("1.1.1.1")
	}
	if g.allow("1.1.1.1") {
		t.Error("4th attempt allowed")
	}
	if !g.allow("2.2.2.2") {
		t.Error("other IP affected")
	}
	g.window = time.Nanosecond
	time.Sleep(time.Millisecond)
	if !g.allow("1.1.1.1") {
		t.Error("window did not expire")
	}
}

func TestSiteCSPAndShell(t *testing.T) {
	csp := siteCSP()
	for _, must := range []string{"default-src 'none'", "connect-src 'none'", "form-action 'none'", "base-uri 'none'", "frame-ancestors 'self' https://okane.stelarlab.co"} {
		if !strings.Contains(csp, must) {
			t.Errorf("siteCSP missing %q: %s", must, csp)
		}
	}
	if strings.Contains(csp, "script-src *") || strings.Contains(csp, "https://cdn") {
		t.Error("siteCSP too open")
	}
	var buf bytes.Buffer
	if err := shellTmpl.Execute(&buf, map[string]any{"Title": `<b>"x"</b>`, "Logo": template.URL("data:image/svg+xml;base64,AAAA"), "Src": "/site/a/page?key=ab12cd"}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, must := range []string{"Made with", "by</span>", `alt="Stelar"`, `<iframe src="/site/a/page?key=ab12cd"`, `sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"`, "background:#000", "height:28px"} {
		if !strings.Contains(out, must) {
			t.Errorf("shell missing %q", must)
		}
	}
	if strings.Contains(out, "<b>") {
		t.Error("title not escaped")
	}
	if !bytes.Contains(stelarLogoSVG, []byte("<svg")) || bytes.Contains(stelarLogoSVG, []byte("#010101")) ||
		!bytes.Contains(stelarLogoSVG, []byte(`fill="white"`)) || !bytes.Contains(stelarLogoSVG, []byte("<mask")) {
		t.Error("embedded logo should be the official white-wordmark SVG, unmodified")
	}
}

func TestSiteHeadersNoTransform(t *testing.T) {
	rec := httptest.NewRecorder()
	siteHeaders(rec, siteCSP())
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store, no-transform" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

func TestCleanSlug(t *testing.T) {
	ok := map[string]string{
		"kedawungsetia":       "kedawungsetia",
		"  Kedawung-Setia  ":  "kedawung-setia",
		"Kedawung Setia":      "kedawung-setia",
		"kedawung_setia":      "kedawung-setia",
		"/site/kedawungsetia": "kedawungsetia",
		"Café Ünïcode":        "cafe-unicode",
		"abc":                 "abc",
		"a--b":                "a-b",
		"-pt-kedawung-setia-": "pt-kedawung-setia",
		"2026-report":         "2026-report",
	}
	for in, want := range ok {
		got, err := cleanSlug(in)
		if err != nil || got != want {
			t.Errorf("cleanSlug(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "   ", "ab", "日本語", "!!!", strings.Repeat("a", 61), "../etc/passwd/x/y"[:2]} {
		if got, err := cleanSlug(bad); err == nil {
			t.Errorf("cleanSlug(%q) accepted as %q", bad, got)
		}
	}
	if got, err := cleanSlug("../etc/passwd"); err != nil || strings.ContainsAny(got, "./") {
		t.Errorf("path-like input must be flattened to a safe slug, got %q, %v", got, err)
	}
}

func TestNotFoundPage(t *testing.T) {
	rec := httptest.NewRecorder()
	notFound(rec)
	body := rec.Body.String()
	if rec.Code != 404 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Errorf("status/type = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, must := range []string{"<h1>Not found</h1>", "<svg", `fill="currentColor"`, "A worried cartoon face", "Made with", `alt="Stelar"`, "prefers-color-scheme:dark"} {
		if !strings.Contains(body, must) {
			t.Errorf("404 page missing %q", must)
		}
	}
	for _, mustNot := range []string{"xpacket", "<metadata", "Illustrator", "<script"} {
		if strings.Contains(body, mustNot) {
			t.Errorf("404 page contains %q", mustNot)
		}
	}
	if h := rec.Header(); h.Get("Cache-Control") != "no-store, no-transform" || !strings.Contains(h.Get("X-Robots-Tag"), "noindex") {
		t.Errorf("headers = %v", h)
	}
	// every failure kind renders the same body (no existence leak); 429 differs only by its own message
	rec2 := httptest.NewRecorder()
	notFound(rec2)
	if rec2.Body.String() != body {
		t.Error("404 body not deterministic")
	}
	rec3 := httptest.NewRecorder()
	renderStatus(rec3, 429, "Too many attempts", "Please wait a few minutes before trying again.")
	if rec3.Code != 429 || !strings.Contains(rec3.Body.String(), "Too many attempts") {
		t.Errorf("429 page: %d", rec3.Code)
	}
}
