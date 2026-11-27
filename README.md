# Okane Factory — Lead Intelligence

Evidence-backed B2B opportunity discovery for publication design and UI/UX/web services.

- `backend/` — Go API + MCP server + background workers (Postgres, poppler for PDFs).
- `dashboard/` — Next.js 16 (App Router, Cache Components, Tailwind 4, Recharts). Password login.

## Run

Requires Docker, Go ≥1.23 (toolchain auto-upgrades), Node 22 + pnpm, and poppler (`brew install poppler`).

```sh
docker compose up -d db                      # Postgres :5432
cd backend && go run .                       # API + MCP + workers :8090 (reads backend/.env)
cd dashboard && pnpm install && pnpm dev     # UI :3000 (reads dashboard/.env.local)
```

Secrets (generated locally, git-ignored):

| File | Keys |
|---|---|
| `backend/.env` | `ADMIN_TOKEN` (dashboard), `AGENT_TOKEN` (agents/MCP), `OWNER_PASSWORD`, `DATABASE_URL`, `BRAVE_API_KEY` (optional) |
| `dashboard/.env.local` | `API_TOKEN` (= ADMIN_TOKEN), `SESSION_SECRET`, `API_URL` (login uses `OWNER_PASSWORD` in `backend/.env`) |

## How it works

- **Publication engine** — PDFs queued from search (Brave API), agents, or the UI. Worker respects robots.txt,
  downloads, dedups by SHA-256, extracts metadata/text (`pdfinfo`/`pdftotext`), classifies category + year, links the
  company by domain (aggregators like idx.co.id stay unassigned for review), renders pages on demand (`pdftoppm`).
  Design evaluation = vision agent reviews cover + internal pages, posts findings per page.
- **Website engine** — worker measures TTFB, HTTPS, size, broken links, heading/alt/label/lang basics, contact
  presence, copyright freshness, tech stack. Visual/UX scores come only from vision analyses (`source=ai`), which
  may not submit "measured" data. Scheduler re-audits every N days (change monitoring).
- **Demand engine** — signals (direct/indirect) always carry source URL + evidence.
- **Scoring** — opportunities carry six 0–100 dimension scores; server computes score/priority from configurable
  weights (Settings) and re-scores everything when weights change. Assessments separate facts from inferences and
  need ≥1 evidence URL. History is append-only; latest per company+category counts.
- **Roles** — `AGENT_TOKEN` can read/write data and draft outreach. Only the dashboard (`ADMIN_TOKEN`) can approve or
  mark outreach sent, accept/reject opportunities, and change settings. Nothing is ever emailed automatically.

## Agents (MCP)

28 tools (search_companies, add_publication, get_publication_pages → images, add_opportunity, draft_outreach, …).
Agents always act with the agent role. Every client needs the agent token in its environment:

```sh
export OKANE_AGENT_TOKEN=$(grep ^AGENT_TOKEN backend/.env | cut -d= -f2)
```

**Claude Code** — `.mcp.json` is in the repo. Run `claude` here and approve the `okane` server once. Elsewhere:
`claude mcp add --transport http okane http://localhost:8090/mcp --header "Authorization: Bearer $OKANE_AGENT_TOKEN"`

**opencode** — `opencode.json` is in the repo (remote, `oauth: false`, header from `{env:OKANE_AGENT_TOKEN}`).
Check with `opencode mcp list`.

**Any client with HTTP + headers** (Cursor, VS Code, Windsurf…): URL `http://localhost:8090/mcp`,
header `Authorization: Bearer <AGENT_TOKEN>`.

**stdio-only clients** (Claude Desktop, Zed, …): build once with `cd backend && go build -o bin/okane .`, then:

```json
{
  "mcpServers": {
    "okane": {
      "command": "/absolute/path/to/okane-factory/backend/bin/okane",
      "args": ["mcp-stdio"],
      "env": { "OKANE_AGENT_TOKEN": "<AGENT_TOKEN>", "OKANE_API_URL": "http://localhost:8090" }
    }
  }
}
```

stdio mode runs the same tools and forwards calls to the running API, so the server still enforces auth.

**claude.ai (web/desktop/mobile)** — Settings → Connectors → Add custom connector → URL
`https://okane-api.stelarlab.co/mcp` (OAuth fields empty) → Connect → approve with `OWNER_PASSWORD`.
The backend is its own OAuth 2.1 server: RFC 9728/8414 metadata, dynamic client registration (only the claude.ai
callbacks and loopback redirects are accepted), PKCE S256, 1 h access tokens, rotating 30-day refresh tokens.
OAuth tokens always get the agent role. Revoke apps under Automation → Connected apps.

## Deployment

| Part | Where | How |
|---|---|---|
| API + MCP + workers | stelar-server-02 `/opt/okane` (`deploy/compose.yml`) | push to `main` → Actions builds `ghcr.io/dikaizm/okane-api` → on server: `docker compose pull && docker compose up -d` |
| Postgres 17 | same compose stack, volume `okane_pgdata` | — |
| TLS / proxy | host Caddy, block in `deploy/Caddyfile.snippet` | `okane-api.stelarlab.co` → `localhost:8031` |
| Dashboard | Vercel project `stelarlab/okane-dashboard` | `cd dashboard && vercel deploy --prod` |

Server secrets live only in `/opt/okane/.env` (see `deploy/.env.example`). Vercel env: `API_URL`, `API_TOKEN`
(= server `ADMIN_TOKEN`), `SESSION_SECRET`. Dashboard login checks `OWNER_PASSWORD` on the API (shared lockout with
OAuth consent). PDFs/page renders load from the API via signed, expiring URLs (no token in the browser).

## REST API (bearer token)

`GET /api/stats` · `GET|POST /api/companies` · `GET|PATCH /api/companies/{id}` · `POST /api/companies/{id}/facts` ·
`GET|POST /api/signals` · `GET|POST /api/publications` · `GET|PATCH /api/publications/{id}` ·
`GET /api/publications/{id}/pages/{n}?w=` · `GET /api/publications/{id}/file` · `POST /api/publications/{id}/analyses` ·
`POST /api/discovery/publications` · `GET /api/discovery/runs` · `GET|POST /api/websites` · `GET /api/websites/{id}` ·
`POST /api/websites/{id}/audit` · `POST /api/websites/{id}/analyses` · `GET|POST /api/opportunities` ·
`PATCH /api/opportunities/{id}` · `GET|POST /api/contacts` · `GET|POST /api/outreach` · `PATCH /api/outreach/{id}` ·
`GET|PUT /api/settings`
