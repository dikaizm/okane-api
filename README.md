# okane-api

API, MCP server and background workers for the Okane lead-intelligence platform (Go + Postgres).
Dashboard: [okane-dashboard](https://github.com/dikaizm/okane-dashboard) (Vercel).

Production: `https://okane-api.stelarlab.co` · MCP: `https://okane-api.stelarlab.co/mcp`

## Run locally

Requires Docker, Go ≥1.23 (toolchain auto-upgrades), poppler (`brew install poppler`).

```sh
docker compose -f compose.dev.yml up -d   # Postgres :5432
cp deploy/.env.example .env               # fill ADMIN_TOKEN, AGENT_TOKEN, OWNER_PASSWORD (≥16-char tokens)
echo 'DATABASE_URL=postgres://okane:okane@localhost:5432/okane?sslmode=disable' >> .env
go run .                                  # :8090 — API + MCP + workers
go test ./...
```

## What it does

- **Publication engine** — PDFs queued from search (Brave API), agents, or the dashboard. Worker respects robots.txt,
  downloads, dedups by SHA-256, extracts metadata/text (`pdfinfo`/`pdftotext`), classifies category + year, links the
  company by domain (aggregators like idx.co.id stay unassigned), renders pages on demand (`pdftoppm`).
- **Website engine** — worker measures TTFB, HTTPS, size, broken links, heading/alt/label/lang basics, contact
  presence, copyright freshness, tech stack. Visual/UX judgement comes only from vision analyses (`source=ai`), which
  may not submit "measured" data. Scheduler re-audits every N days.
- **Demand signals** — always carry source URL + evidence.
- **Scoring** — six 0–100 dimension scores per opportunity; server computes score/priority from configurable weights
  and re-scores on change. Facts vs inferences kept apart, ≥1 evidence URL required, history append-only.
- **Roles** — `ADMIN_TOKEN` = dashboard (human decisions). `AGENT_TOKEN` and OAuth tokens = agents: read/write data,
  draft outreach, but never approve/send outreach, review opportunities or change settings. Nothing is emailed.

## MCP

34 tools (search_companies, add_publication, get_publication_pages → images, add_opportunity, draft_outreach, …).

**Prospect redesign sites** — an agent builds a one-page redesign concept and publishes it at
`https://dev.stelarlab.co/site/{company-slug}?key={6 chars}`. Brief comes from the dashboard's Site tab or straight from
the chat (`save_site_brief`); `get_site` reads brief/link/versions (+ HTML to iterate), `publish_site` publishes a
self-contained HTML document (`html`, or `file_path` via the stdio proxy). Versions are append-only; the first publish goes
live immediately, a human can rotate the key or unpublish (an agent can't put an unpublished site back live).
Every page is served inside a fixed black bar "Made with ♥ by Stelar" (the page runs in a sandboxed iframe below it:
no top navigation, storage or network access; CSP `connect-src 'none'`), is `noindex`, and wrong key / unknown slug /
unpublished all return the same 404.
The address defaults to the company name and can be changed (`set_site_address`, or `slug` on `publish_site`, or the
dashboard): lowercase letters, digits, single hyphens, 3–60 chars, unique. Earlier addresses stay valid as aliases and
308-redirect to the current one (only with the right key), so links already sent keep working. Failed keys are rate-limited per IP (10 / 10 min).

**Website screenshots** — agents take screenshots with their own browser tools and attach them:
`save_website_screenshot` with `file_path` (stdio proxy reads the local file), a public `image_url`, or `image_base64`
(png/jpeg/webp/gif ≤10 MB). `get_website_screenshot` returns a stored image; `get_website` lists them. Reference
screenshot ids in `add_website_analysis.screenshots`. Images show in the dashboard's company Website tab.

| Client | Setup |
|---|---|
| **claude.ai** (web/desktop/mobile) | Settings → Connectors → Add custom connector → URL `…/mcp`, OAuth fields empty → Connect → approve with `OWNER_PASSWORD` |
| **Claude Code** | `.mcp.json` here (static token from `OKANE_AGENT_TOKEN`), or `claude mcp add --transport http okane https://okane-api.stelarlab.co/mcp` (OAuth) |
| **opencode** | `opencode.json` here (`oauth: false`, header from `{env:OKANE_AGENT_TOKEN}`) |
| **HTTP clients** (Cursor, VS Code…) | URL + header `Authorization: Bearer <AGENT_TOKEN>` |
| **stdio-only clients** | `go build -o bin/okane .` then command `bin/okane mcp-stdio` with env `OKANE_AGENT_TOKEN`, `OKANE_API_URL` |

OAuth: built-in authorization server — RFC 9728/8414 metadata, dynamic client registration (claude.ai callbacks +
loopback only), PKCE S256, 1 h access tokens, rotating 30-day refresh tokens. Consent uses `OWNER_PASSWORD` with a
shared lockout (10 failures / 15 min). Revoke apps in the dashboard (Automation → Connected apps).

## Deploy (stelar-server-02)

Push to `main` → Actions runs tests and pushes `ghcr.io/dikaizm/okane-api:{latest,sha-…}`. On the server:

```sh
cd /opt/okane                      # compose.yml = deploy/compose.yml, secrets in .env (deploy/.env.example)
API_TAG=sha-<commit> docker compose pull api && API_TAG=sha-<commit> docker compose up -d api
```

Host Caddy terminates TLS (`deploy/Caddyfile.snippet`) → `localhost:8031`. Postgres runs in the same stack.

## REST API (bearer token)

`GET /api/stats` · `GET|POST /api/companies` · `GET|PATCH /api/companies/{id}` · `POST /api/companies/{id}/facts` ·
`GET|POST /api/signals` · `GET|POST /api/publications` · `GET|PATCH /api/publications/{id}` ·
`GET /api/publications/{id}/pages/{n}?w=` · `GET /api/publications/{id}/file` · `POST /api/publications/{id}/analyses` ·
`POST /api/discovery/publications` · `GET /api/discovery/runs` · `GET|POST /api/websites` · `GET /api/websites/{id}` ·
`POST /api/websites/{id}/audit` · `POST /api/websites/{id}/analyses` · `GET|POST /api/opportunities` ·
`PATCH /api/opportunities/{id}` · `GET|POST /api/contacts` · `GET|POST /api/outreach` · `PATCH /api/outreach/{id}` ·
`GET /api/companies/{id}/site` · `PUT .../site/brief` · `POST .../site/publish` · `PUT .../site/slug` · `POST .../site/rotate-key` ·
`PATCH .../site` · `GET /site/{slug}?key=` (public) · `GET|PUT /api/settings` · `GET|POST /api/websites/{id}/screenshots` · `GET /api/screenshots/{id}/image` ·
`DELETE /api/screenshots/{id}` · `GET /api/oauth/clients` · `DELETE /api/oauth/clients/{id}` · `POST /api/owner/verify`

Signed (no token): `GET /files/publications/{id}/file|pages/{n}?exp=&sig=`, `GET /files/screenshots/{id}?exp=&sig=` — HMAC-SHA256(ADMIN_TOKEN, `path|exp`).
