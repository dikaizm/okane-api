package main

import (
	"bytes"
	"image"
	"image/png"
	"net"
	"net/url"
	"testing"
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
