-- Applied on every boot; must stay idempotent. Analysis/opportunity tables are
-- append-only so history is preserved (spec §11, §14.12).

CREATE TABLE IF NOT EXISTS companies (
  id          BIGSERIAL PRIMARY KEY,
  name        TEXT NOT NULL,
  domain      TEXT UNIQUE,              -- normalized host, dedup key
  website     TEXT,
  industry    TEXT,
  country     TEXT,
  city        TEXT,
  description TEXT,
  size_class  TEXT,
  status      TEXT NOT NULL DEFAULT 'discovered' CHECK (status IN (
                'discovered','researching','qualified','ready','contacted',
                'replied','meeting','proposal','won','lost')),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Every enrichment data point keeps source, confidence and verified-vs-estimate.
CREATE TABLE IF NOT EXISTS company_facts (
  id           BIGSERIAL PRIMARY KEY,
  company_id   BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
  key          TEXT NOT NULL,           -- employees, revenue, founded, linkedin, ...
  value        TEXT NOT NULL,
  verified     BOOLEAN NOT NULL DEFAULT false,
  confidence   REAL CHECK (confidence BETWEEN 0 AND 1),
  source_url   TEXT NOT NULL,
  collected_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS publications (
  id            BIGSERIAL PRIMARY KEY,
  company_id    BIGINT REFERENCES companies(id) ON DELETE SET NULL,
  url           TEXT NOT NULL UNIQUE,
  sha256        TEXT UNIQUE,            -- duplicate document detection
  title         TEXT,
  category      TEXT,                   -- annual_report, sustainability_report, company_profile, ...
  year          INT,
  page_count    INT,
  file_ref      TEXT,
  discovered_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS publication_analyses (
  id             BIGSERIAL PRIMARY KEY,
  publication_id BIGINT NOT NULL REFERENCES publications(id) ON DELETE CASCADE,
  overall_score  INT CHECK (overall_score BETWEEN 0 AND 100),
  scores         JSONB NOT NULL DEFAULT '{}',  -- typography, layout, hierarchy, dataviz, ...
  page_findings  JSONB NOT NULL DEFAULT '[]',  -- [{page, issue, evidence, screenshot}]
  model          TEXT,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS websites (
  id         BIGSERIAL PRIMARY KEY,
  company_id BIGINT REFERENCES companies(id) ON DELETE SET NULL,
  url        TEXT NOT NULL UNIQUE,
  tech       JSONB NOT NULL DEFAULT '{}',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS website_analyses (
  id          BIGSERIAL PRIMARY KEY,
  website_id  BIGINT NOT NULL REFERENCES websites(id) ON DELETE CASCADE,
  scores      JSONB NOT NULL DEFAULT '{}',  -- visual, ux, responsive, a11y, perf, business
  measured    JSONB NOT NULL DEFAULT '{}',  -- raw Lighthouse/axe output: measured, never AI-invented
  ai_findings JSONB NOT NULL DEFAULT '[]',
  screenshots JSONB NOT NULL DEFAULT '[]',
  model       TEXT,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS signals (
  id            BIGSERIAL PRIMARY KEY,
  company_id    BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL CHECK (kind IN ('direct','indirect')),
  type          TEXT NOT NULL,          -- hiring_designer, tender, rebrand, expansion, ...
  title         TEXT NOT NULL,
  evidence      TEXT NOT NULL,
  source_url    TEXT NOT NULL,
  signal_date   DATE,
  confidence    REAL CHECK (confidence BETWEEN 0 AND 1),
  discovered_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (company_id, source_url)
);

CREATE TABLE IF NOT EXISTS opportunities (
  id               BIGSERIAL PRIMARY KEY,
  company_id       BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
  service_category TEXT NOT NULL,
  score            INT NOT NULL CHECK (score BETWEEN 0 AND 100),
  priority         TEXT NOT NULL CHECK (priority IN ('high','medium','low')),
  assessment       JSONB NOT NULL DEFAULT '{}', -- facts vs inferences, evidence ids, approach, risks
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS contacts (
  id         BIGSERIAL PRIMARY KEY,
  company_id BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
  name       TEXT,
  role       TEXT,
  email      TEXT,
  linkedin   TEXT,
  verified   BOOLEAN NOT NULL DEFAULT false,
  source_url TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS outreach (
  id           BIGSERIAL PRIMARY KEY,
  company_id   BIGINT NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
  contact_id   BIGINT REFERENCES contacts(id) ON DELETE SET NULL,
  subject      TEXT,
  body         TEXT,
  status       TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved','sent','replied')),
  sent_at      TIMESTAMPTZ,               -- set manually; never auto-sent (spec §9)
  follow_up_at DATE,
  notes        TEXT,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS signals_company_idx ON signals(company_id, discovered_at DESC);
CREATE INDEX IF NOT EXISTS opps_company_idx ON opportunities(company_id, service_category, created_at DESC);

-- ---- v2: engines, scoring, automation ----

-- publications double as the durable work queue: pending → processed | failed | duplicate
ALTER TABLE publications ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'pending';
ALTER TABLE publications ADD COLUMN IF NOT EXISTS error TEXT;
ALTER TABLE publications ADD COLUMN IF NOT EXISTS duplicate_of BIGINT REFERENCES publications(id) ON DELETE SET NULL;
ALTER TABLE publications ADD COLUMN IF NOT EXISTS source_query TEXT;
ALTER TABLE publications ADD COLUMN IF NOT EXISTS search_title TEXT;
ALTER TABLE publications ADD COLUMN IF NOT EXISTS snippet TEXT;
ALTER TABLE publications ADD COLUMN IF NOT EXISTS size_bytes BIGINT;
ALTER TABLE publications ADD COLUMN IF NOT EXISTS meta JSONB NOT NULL DEFAULT '{}';  -- pdfinfo output
ALTER TABLE publications ADD COLUMN IF NOT EXISTS text_excerpt TEXT;                 -- first pages
ALTER TABLE publications ADD COLUMN IF NOT EXISTS processed_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS publications_status_idx ON publications(status, discovered_at);
CREATE INDEX IF NOT EXISTS publications_company_idx ON publications(company_id, year);

ALTER TABLE websites ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'pending';  -- pending → audited | failed
ALTER TABLE websites ADD COLUMN IF NOT EXISTS error TEXT;
ALTER TABLE websites ADD COLUMN IF NOT EXISTS last_audit_at TIMESTAMPTZ;
ALTER TABLE website_analyses ADD COLUMN IF NOT EXISTS overall_score INT CHECK (overall_score BETWEEN 0 AND 100);
ALTER TABLE website_analyses ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'heuristic'; -- heuristic | lighthouse | ai | ...

ALTER TABLE opportunities ADD COLUMN IF NOT EXISTS dimensions JSONB NOT NULL DEFAULT '{}';  -- 0-100 per scoring dimension
ALTER TABLE opportunities ADD COLUMN IF NOT EXISTS review_status TEXT NOT NULL DEFAULT 'pending'
  CHECK (review_status IN ('pending','accepted','rejected'));
ALTER TABLE opportunities ADD COLUMN IF NOT EXISTS created_by TEXT;

ALTER TABLE publication_analyses ADD COLUMN IF NOT EXISTS created_by TEXT;
ALTER TABLE website_analyses ADD COLUMN IF NOT EXISTS created_by TEXT;
ALTER TABLE contacts ADD COLUMN IF NOT EXISTS created_by TEXT;
ALTER TABLE outreach ADD COLUMN IF NOT EXISTS created_by TEXT;
ALTER TABLE signals ADD COLUMN IF NOT EXISTS created_by TEXT;
ALTER TABLE outreach ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

CREATE TABLE IF NOT EXISTS settings (
  key        TEXT PRIMARY KEY,
  value      JSONB NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS discovery_runs (
  id          BIGSERIAL PRIMARY KEY,
  kind        TEXT NOT NULL,             -- publications
  trigger     TEXT NOT NULL,             -- manual | schedule | agent
  params      JSONB NOT NULL DEFAULT '{}',
  queries     INT NOT NULL DEFAULT 0,
  found       INT NOT NULL DEFAULT 0,
  inserted    INT NOT NULL DEFAULT 0,
  error       TEXT,
  started_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at TIMESTAMPTZ
);

-- ---- v3: OAuth for remote MCP clients (claude.ai) ----
CREATE TABLE IF NOT EXISTS oauth_clients (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  redirect_uris JSONB NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS oauth_tokens (
  hash       TEXT PRIMARY KEY,                -- sha256 of the token; raw tokens are never stored
  kind       TEXT NOT NULL CHECK (kind IN ('access','refresh')),
  client_id  TEXT NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
  expires_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---- v4: website screenshots (server-captured or agent-uploaded) ----
CREATE TABLE IF NOT EXISTS screenshots (
  id         BIGSERIAL PRIMARY KEY,
  website_id BIGINT NOT NULL REFERENCES websites(id) ON DELETE CASCADE,
  page_url   TEXT NOT NULL,
  viewport   TEXT NOT NULL DEFAULT 'desktop' CHECK (viewport IN ('desktop','mobile','tablet','other')),
  label      TEXT,
  note       TEXT,
  file       TEXT NOT NULL,              -- sha256.ext under DATA_DIR/screenshots
  mime       TEXT NOT NULL,
  width      INT,
  height     INT,
  bytes      INT NOT NULL,
  source     TEXT NOT NULL CHECK (source IN ('server','agent')),
  created_by TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS screenshots_website_idx ON screenshots(website_id, created_at DESC);

-- ---- v5: prospect redesign sites (one self-contained HTML page per company, versioned) ----
CREATE TABLE IF NOT EXISTS sites (
  id              BIGSERIAL PRIMARY KEY,
  company_id      BIGINT NOT NULL UNIQUE REFERENCES companies(id) ON DELETE CASCADE,
  slug            TEXT NOT NULL UNIQUE,            -- stable: never changes when the company is renamed
  key             TEXT NOT NULL CHECK (key ~ '^[a-z0-9]{6}$'),
  brief           TEXT NOT NULL DEFAULT '',
  published       BOOLEAN NOT NULL DEFAULT false,
  current_version INT NOT NULL DEFAULT 0,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS site_versions (
  site_id    BIGINT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  version    INT NOT NULL,
  html       TEXT NOT NULL,
  note       TEXT,
  created_by TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (site_id, version)
);

-- ---- v6: editable site address — old slugs keep working as aliases that redirect to the current one ----
CREATE TABLE IF NOT EXISTS site_aliases (
  slug       TEXT PRIMARY KEY,
  site_id    BIGINT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS site_aliases_site_idx ON site_aliases(site_id);
