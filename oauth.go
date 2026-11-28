package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Minimal OAuth 2.1 authorization server so remote MCP clients (claude.ai, Claude Code, opencode…) can connect
// without a static token: RFC 9728 protected-resource metadata, RFC 8414 server metadata, RFC 7591 dynamic client
// registration, authorization code + PKCE S256, rotating refresh tokens. The human consents with OWNER_PASSWORD.
// Issued tokens always carry the agent role.

const (
	accessTTL  = time.Hour
	refreshTTL = 30 * 24 * time.Hour
	codeTTL    = 5 * time.Minute
)

func oauthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", protectedResourceMeta)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/{rest...}", protectedResourceMeta)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", authServerMeta)
	mux.HandleFunc("GET /.well-known/openid-configuration", authServerMeta)
	mux.HandleFunc("POST /oauth/register", registerClient)
	mux.HandleFunc("GET /oauth/authorize", authorizePage)
	mux.HandleFunc("POST /oauth/authorize", authorizeSubmit)
	mux.HandleFunc("POST /oauth/token", tokenEndpoint)
	mux.HandleFunc("GET /api/oauth/clients", listOAuthClients)
	mux.HandleFunc("DELETE /api/oauth/clients/{id}", revokeOAuthClient)
	mux.HandleFunc("POST /api/owner/verify", verifyOwner)
	mux.HandleFunc("GET /files/publications/{id}/file", signedFile(publicationFile))
	mux.HandleFunc("GET /files/publications/{id}/pages/{page}", signedFile(publicationPage))
}

// publicPath = reachable without a bearer token.
func publicPath(p string) bool {
	return p == "/api/health" || strings.HasPrefix(p, "/.well-known/") || strings.HasPrefix(p, "/oauth/") ||
		strings.HasPrefix(p, "/files/") || // signed URLs, verified in signedFile
		strings.HasPrefix(p, "/site/") || p == "/site-not-found" // key-gated prospect sites (verified in serveSite) + 404 page
}

// baseURL is PUBLIC_URL, or derived from the request (works behind a TLS-terminating proxy).
func baseURL(r *http.Request) string {
	if u := os.Getenv("PUBLIC_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if proto == "" {
		proto = "http"
		if r.TLS != nil {
			proto = "https"
		}
	}
	return proto + "://" + r.Host
}

func challenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+baseURL(r)+`/.well-known/oauth-protected-resource/mcp"`)
	fail(w, 401, "unauthorized")
}

func protectedResourceMeta(w http.ResponseWriter, r *http.Request) {
	b := baseURL(r)
	writeJSON(w, 200, map[string]any{
		"resource":                 b + "/mcp",
		"authorization_servers":    []string{b},
		"scopes_supported":         []string{"okane"},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Okane lead intelligence",
	})
}

func authServerMeta(w http.ResponseWriter, r *http.Request) {
	b := baseURL(r)
	writeJSON(w, 200, map[string]any{
		"issuer":                                b,
		"authorization_endpoint":                b + "/oauth/authorize",
		"token_endpoint":                        b + "/oauth/token",
		"registration_endpoint":                 b + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      []string{"okane"},
	})
}

// redirectAllowed: hosted Claude callbacks (or OAUTH_REDIRECT_ALLOWLIST) and loopback redirects for local CLIs.
func redirectAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") {
		return true
	}
	allow := env("OAUTH_REDIRECT_ALLOWLIST", "https://claude.ai/api/mcp/auth_callback,https://claude.com/api/mcp/auth_callback")
	for _, a := range strings.Split(allow, ",") {
		if raw == strings.TrimSpace(a) {
			return true
		}
	}
	return false
}

// redirectMatches compares exactly, except loopback ports are ignored (RFC 8252 §7.3).
func redirectMatches(registered []string, got string) bool {
	g, err := url.Parse(got)
	if err != nil {
		return false
	}
	for _, reg := range registered {
		if reg == got {
			return true
		}
		r, err := url.Parse(reg)
		if err == nil && r.Scheme == "http" && (r.Hostname() == "localhost" || r.Hostname() == "127.0.0.1") &&
			g.Scheme == r.Scheme && g.Hostname() == r.Hostname() && g.Path == r.Path {
			return true
		}
	}
	return false
}

type oauthClient struct {
	ID           string   `json:"client_id"`
	Name         string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

func registerClient(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.RedirectURIs) == 0 {
		oauthErr(w, 400, "invalid_client_metadata", "redirect_uris required")
		return
	}
	for _, u := range in.RedirectURIs {
		if !redirectAllowed(u) {
			oauthErr(w, 400, "invalid_redirect_uri", "redirect_uri not allowed: "+u)
			return
		}
	}
	name := strings.TrimSpace(in.ClientName)
	if name == "" {
		name = "MCP client"
	}
	c := oauthClient{ID: "okc_" + randToken(16), Name: truncate(name, 80), RedirectURIs: in.RedirectURIs}
	uris, _ := json.Marshal(c.RedirectURIs)
	if _, err := db.Exec(r.Context(), `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ($1, $2, $3)`, c.ID, c.Name, uris); err != nil {
		respond(w, nil, err)
		return
	}
	writeJSON(w, 201, map[string]any{
		"client_id": c.ID, "client_name": c.Name, "redirect_uris": c.RedirectURIs, "client_id_issued_at": time.Now().Unix(),
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func loadClient(ctx context.Context, id string) (oauthClient, error) {
	var c oauthClient
	var uris []byte
	err := db.QueryRow(ctx, `SELECT id, name, redirect_uris FROM oauth_clients WHERE id = $1`, id).Scan(&c.ID, &c.Name, &uris)
	if err == nil {
		err = json.Unmarshal(uris, &c.RedirectURIs)
	}
	return c, err
}

// ---- authorize ----

type authReq struct {
	Client                                                        oauthClient
	RedirectURI, State, Challenge, Scope, Resource, Error, Notice string
}

// parseAuthReq validates the request; a non-empty string means show an error page (never redirect to an unverified URI).
func parseAuthReq(r *http.Request) (authReq, string) {
	q := r.Form
	a := authReq{RedirectURI: q.Get("redirect_uri"), State: q.Get("state"), Challenge: q.Get("code_challenge"),
		Scope: q.Get("scope"), Resource: q.Get("resource")}
	c, err := loadClient(r.Context(), q.Get("client_id"))
	if err != nil {
		return a, "Unknown client. Remove and re-add the connector."
	}
	a.Client = c
	if !redirectMatches(c.RedirectURIs, a.RedirectURI) {
		return a, "redirect_uri does not match the registered client."
	}
	if q.Get("response_type") != "code" || a.Challenge == "" || q.Get("code_challenge_method") != "S256" {
		return a, "Requires response_type=code with a PKCE S256 code_challenge."
	}
	return a, ""
}

var consentTmpl = template.Must(template.New("c").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>Authorize — Okane</title>
<style>:root{color-scheme:light dark;--bg:#f8f8f9;--card:#fff;--fg:#18181b;--muted:#71717a;--border:#e4e4e7;--accent:#1d4ed8}
@media(prefers-color-scheme:dark){:root{--bg:#09090b;--card:#131316;--fg:#f4f4f5;--muted:#a1a1aa;--border:#27272a;--accent:#60a5fa}}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--fg);font:14px/1.5 system-ui,sans-serif;padding:16px}
form{background:var(--card);border:1px solid var(--border);border-radius:10px;padding:24px;max-width:380px;width:100%;display:grid;gap:12px}
h1{font-size:16px;margin:0}p{margin:0;color:var(--muted)}input[type=password]{padding:8px 10px;border:1px solid var(--border);border-radius:6px;background:var(--bg);color:var(--fg);font:inherit}
.row{display:flex;gap:8px}button{flex:1;padding:8px;border-radius:6px;border:1px solid var(--border);background:transparent;color:var(--fg);font:inherit;cursor:pointer}
button.primary{background:var(--accent);border-color:var(--accent);color:#fff}.err{color:#dc2626}ul{margin:0;padding-left:18px;color:var(--muted)}</style></head>
<body><form method="post">
{{if .Error}}<h1>Can't authorize</h1><p class="err">{{.Error}}</p>{{else}}
<h1>Allow “{{.Client.Name}}” to use Okane?</h1>
<p>It will act as an <strong>agent</strong>. It can:</p>
<ul><li>search and add companies, publications, websites, signals, contacts</li><li>record opportunity assessments and draft outreach</li></ul>
<p>It cannot approve or send outreach, review opportunities, or change settings.</p>
{{if .Notice}}<p class="err" role="alert">{{.Notice}}</p>{{end}}
<label>Owner password<br><input type="password" name="password" autocomplete="current-password" autofocus required style="width:100%;box-sizing:border-box"></label>
<input type="hidden" name="client_id" value="{{.Client.ID}}"><input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="state" value="{{.State}}"><input type="hidden" name="code_challenge" value="{{.Challenge}}">
<input type="hidden" name="code_challenge_method" value="S256"><input type="hidden" name="response_type" value="code">
<input type="hidden" name="scope" value="{{.Scope}}"><input type="hidden" name="resource" value="{{.Resource}}">
<div class="row"><button name="decision" value="deny" formnovalidate>Deny</button><button class="primary" name="decision" value="allow">Allow</button></div>
<p style="font-size:12px">Redirects to {{.RedirectURI}}</p>{{end}}
</form></body></html>`))

func renderConsent(w http.ResponseWriter, a authReq, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Frame-Options", "DENY") // no clickjacking of the consent screen
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	consentTmpl.Execute(w, a)
}

func authorizePage(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	a, msg := parseAuthReq(r)
	if os.Getenv("OWNER_PASSWORD") == "" {
		msg = "OAuth is disabled: set OWNER_PASSWORD on the server."
	}
	a.Error = msg
	renderConsent(w, a, map[bool]int{true: 400, false: 200}[msg != ""])
}

func authorizeSubmit(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	a, msg := parseAuthReq(r) // re-validate: hidden fields are untrusted
	if msg != "" || os.Getenv("OWNER_PASSWORD") == "" {
		a.Error = msg
		renderConsent(w, a, 400)
		return
	}
	back := func(params url.Values) {
		params.Set("state", a.State)
		params.Set("iss", baseURL(r))
		sep := "?"
		if strings.Contains(a.RedirectURI, "?") {
			sep = "&"
		}
		http.Redirect(w, r, a.RedirectURI+sep+params.Encode(), http.StatusFound)
	}
	if r.Form.Get("decision") != "allow" {
		back(url.Values{"error": {"access_denied"}})
		return
	}
	if !loginGate.allow() {
		a.Notice = "Too many failed attempts. Try again in 15 minutes."
		renderConsent(w, a, 429)
		return
	}
	if !passwordOK(r.Form.Get("password")) {
		loginGate.fail()
		a.Notice = "Wrong password."
		renderConsent(w, a, 401)
		return
	}
	code := randToken(32)
	codes.Store(code, authCode{ClientID: a.Client.ID, RedirectURI: a.RedirectURI, Challenge: a.Challenge, Expires: time.Now().Add(codeTTL)})
	back(url.Values{"code": {code}})
}

func passwordOK(p string) bool {
	want := sha256.Sum256([]byte(os.Getenv("OWNER_PASSWORD")))
	got := sha256.Sum256([]byte(p))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1
}

// loginGate: ponytail: one global failure window (not per IP); 10 failures / 15 min locks consent for everyone.
var loginGate = &gate{}

type gate struct {
	mu    sync.Mutex
	fails []time.Time
}

func (g *gate) prune() {
	cut := time.Now().Add(-15 * time.Minute)
	for len(g.fails) > 0 && g.fails[0].Before(cut) {
		g.fails = g.fails[1:]
	}
}
func (g *gate) allow() bool { g.mu.Lock(); defer g.mu.Unlock(); g.prune(); return len(g.fails) < 10 }
func (g *gate) fail()       { g.mu.Lock(); defer g.mu.Unlock(); g.fails = append(g.fails, time.Now()) }

type authCode struct {
	ClientID, RedirectURI, Challenge string
	Expires                          time.Time
}

var codes sync.Map // code → authCode; in memory: a restart only invalidates codes in flight (5 min)

// ---- token ----

func tokenEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthErr(w, 400, "invalid_request", "form body required")
		return
	}
	f, ctx := r.PostForm, r.Context()
	clientID := f.Get("client_id")
	switch f.Get("grant_type") {
	case "authorization_code":
		v, ok := codes.LoadAndDelete(f.Get("code")) // single use
		c, _ := v.(authCode)
		if !ok || time.Now().After(c.Expires) || c.ClientID != clientID || c.RedirectURI != f.Get("redirect_uri") {
			oauthErr(w, 400, "invalid_grant", "code invalid, expired, or not issued to this client/redirect")
			return
		}
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(c.Challenge)) != 1 {
			oauthErr(w, 400, "invalid_grant", "PKCE verification failed")
			return
		}
	case "refresh_token":
		// Rotation: the old refresh token is consumed atomically.
		tag, err := db.Exec(ctx, `DELETE FROM oauth_tokens WHERE hash = $1 AND kind = 'refresh' AND client_id = $2 AND expires_at > now()`,
			hashToken(f.Get("refresh_token")), clientID)
		if err != nil {
			respond(w, nil, err)
			return
		}
		if tag.RowsAffected() == 0 {
			oauthErr(w, 400, "invalid_grant", "refresh token invalid or expired")
			return
		}
	default:
		oauthErr(w, 400, "unsupported_grant_type", "use authorization_code or refresh_token")
		return
	}
	access, refresh := randToken(32), randToken(32)
	_, err := db.Exec(ctx, `INSERT INTO oauth_tokens (hash, kind, client_id, expires_at) VALUES
		($1, 'access', $3, now() + make_interval(secs => $4)), ($2, 'refresh', $3, now() + make_interval(secs => $5))`,
		hashToken(access), hashToken(refresh), clientID, accessTTL.Seconds(), refreshTTL.Seconds())
	if err != nil {
		respond(w, nil, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(accessTTL.Seconds()),
		"refresh_token": refresh, "scope": "okane"})
}

// oauthAgent returns the client name for a valid access token.
func oauthAgent(ctx context.Context, tok string) (string, bool) {
	if tok == "" {
		return "", false
	}
	var name string
	err := db.QueryRow(ctx, `SELECT c.name FROM oauth_tokens t JOIN oauth_clients c ON c.id = t.client_id
		WHERE t.hash = $1 AND t.kind = 'access' AND t.expires_at > now()`, hashToken(tok)).Scan(&name)
	return name, err == nil
}

// ---- admin: connected apps ----

func listOAuthClients(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	listJSON(w, r, `SELECT c.id, c.name AS client_name, c.redirect_uris, c.created_at,
		(SELECT count(*) FROM oauth_tokens t WHERE t.client_id = c.id AND t.expires_at > now()) AS active_tokens
		FROM oauth_clients c`, filter{}, "ORDER BY c.created_at DESC")
}

func revokeOAuthClient(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	_, err := db.Exec(r.Context(), `DELETE FROM oauth_clients WHERE id = $1`, r.PathValue("id")) // cascades tokens
	respond(w, map[string]bool{"revoked": true}, err)
}

// ---- helpers ----

func randToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

func oauthErr(w http.ResponseWriter, code int, kind, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, code, map[string]string{"error": kind, "error_description": desc})
}

// ---- owner login for the dashboard: same password + lockout as OAuth consent ----

func verifyOwner(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	var in struct{ Password string }
	if !decode(w, r, &in) {
		return
	}
	switch {
	case os.Getenv("OWNER_PASSWORD") == "":
		fail(w, 503, "OWNER_PASSWORD not set on the API server")
	case !loginGate.allow():
		fail(w, 429, "Too many failed attempts. Try again in 15 minutes.")
	case !passwordOK(in.Password):
		loginGate.fail()
		fail(w, 401, "Wrong password")
	default:
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

// ---- signed file URLs: browsers fetch PDFs/page renders directly, no token exposed ----
// sig = hex(HMAC-SHA256(ADMIN_TOKEN, path + "|" + exp)); the dashboard signs with the same token.

func signedFile(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		exp, _ := strconv.ParseInt(r.URL.Query().Get("exp"), 10, 64)
		mac := hmac.New(sha256.New, []byte(os.Getenv("ADMIN_TOKEN")))
		mac.Write([]byte(r.URL.Path + "|" + strconv.FormatInt(exp, 10)))
		want := hex.EncodeToString(mac.Sum(nil))
		if exp < time.Now().Unix() || !hmac.Equal([]byte(want), []byte(r.URL.Query().Get("sig"))) {
			fail(w, 403, "link expired or invalid")
			return
		}
		h(w, r)
	}
}
