import Link from "next/link";
import { notFound } from "next/navigation";
import {
  ApiError, get, STATUSES, type Company, type Contact, type Fact, type Opportunity, type Outreach,
  type Publication, type Settings, type Signal, type Website, type WebsiteAnalysis,
} from "@/lib/api";
import { Form } from "@/components/form";
import {
  Badge, Ext, Field, fmtDate, label, one, PriorityBadge, Score, Section, StatusBadge, Table, Tabs,
} from "@/components/ui";
import {
  addContact, addFact, addOpportunity, addWebsite, draftOutreach, reaudit,
  updateCompany, updateOutreach,
} from "@/app/actions";
import { ContactTable, OpportunityCard, OutreachCard, PubCard, SignalForm, SignalList } from "@/components/records";

type Detail = {
  company: Company; facts: Fact[]; signals: Signal[]; publications: Publication[]; websites: Website[];
  opportunities: Opportunity[]; contacts: Contact[]; outreach: Outreach[];
};

const TABS: [string, string][] = [
  ["overview", "Overview"], ["publications", "Publications"], ["website", "Website"],
  ["opportunities", "Opportunities"], ["contacts", "Contacts"], ["outreach", "Outreach"],
];

export default async function CompanyPage({ params, searchParams }: PageProps<"/companies/[id]">) {
  const { id } = await params;
  const sp = await searchParams;
  const tab = one(sp.tab) || "overview";
  const d = await get<Detail>(`/companies/${id}`).catch((e) => {
    if (e instanceof ApiError && e.status === 404) notFound();
    throw e;
  });
  const c = d.company;
  const counts: Record<string, number> = {
    publications: d.publications.length, website: d.websites.length, opportunities: d.opportunities.length,
    contacts: d.contacts.length, outreach: d.outreach.length,
  };

  return (
    <div className="space-y-5">
      {sp.duplicate && <div className="card border-accent p-3 text-sm">Company already existed (same domain) — showing the existing record.</div>}

      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <Link href="/companies" className="text-xs text-muted hover:text-foreground">← Companies</Link>
          <h1 className="text-xl font-semibold tracking-tight">{c.name}</h1>
          <div className="text-sm text-muted">
            {[c.industry, [c.city, c.country].filter(Boolean).join(", "), c.size_class].filter(Boolean).join(" · ") || "No profile yet"}
          </div>
          {c.website && <div className="text-sm"><Ext href={c.website}>{c.domain ?? c.website}</Ext></div>}
        </div>
        <div className="flex flex-wrap items-center gap-3">
          {c.score != null && <span className="flex items-center gap-2 text-sm">Lead score <Score v={c.score} /> <PriorityBadge p={c.priority} /></span>}
          <Form action={updateCompany.bind(null, c.id)} className="flex gap-2">
            <select name="status" defaultValue={c.status} aria-label="Pipeline status" className="input capitalize">
              {STATUSES.map((s) => <option key={s} value={s}>{s}</option>)}
            </select>
            <button className="btn">Move</button>
          </Form>
        </div>
      </div>

      <Tabs base={`/companies/${c.id}`} current={tab}
        tabs={TABS.map(([k, n]) => [k, counts[k] ? `${n} (${counts[k]})` : n])} />

      {tab === "overview" && <OverviewTab d={d} />}
      {tab === "publications" && <PublicationsTab pubs={d.publications} />}
      {tab === "website" && <WebsiteTab d={d} />}
      {tab === "opportunities" && <OpportunitiesTab d={d} />}
      {tab === "contacts" && <ContactsTab d={d} />}
      {tab === "outreach" && <OutreachTab d={d} />}
    </div>
  );
}

function OverviewTab({ d }: { d: Detail }) {
  const c = d.company;
  return (
    <div className="grid gap-6 xl:grid-cols-2">
      <div className="space-y-6">
        <Section title="Business profile">
          <Form action={updateCompany.bind(null, c.id)} className="card grid gap-2 p-4 sm:grid-cols-2">
            <Field label="Name"><input name="name" defaultValue={c.name} className="input" /></Field>
            <Field label="Industry"><input name="industry" defaultValue={c.industry ?? ""} className="input" /></Field>
            <Field label="City"><input name="city" defaultValue={c.city ?? ""} className="input" /></Field>
            <Field label="Country"><input name="country" defaultValue={c.country ?? ""} className="input" /></Field>
            <Field label="Size class"><input name="size_class" defaultValue={c.size_class ?? ""} className="input" /></Field>
            <Field label="Description" wide><textarea name="description" rows={3} defaultValue={c.description ?? ""} className="input" /></Field>
            <div><button className="btn">Save profile</button></div>
          </Form>
        </Section>

        <Section title={`Sourced facts (${d.facts.length})`}>
          <Table head={["Fact", "Value", "Verified", "Source", "Collected"]} empty="No enrichment yet. Revenue and employee counts appear here only with a source."
            rows={d.facts.map((f) => [label(f.key), f.value,
              f.verified ? <Badge key="v" tone="ok">verified</Badge> : <Badge key="v" tone="warn">estimate{f.confidence != null ? ` ${f.confidence}` : ""}</Badge>,
              <Ext key="s" href={f.source_url}>source</Ext>, fmtDate(f.collected_at)])} />
          <details className="card p-4">
            <summary className="cursor-pointer text-sm font-medium">Add fact</summary>
            <Form action={addFact.bind(null, c.id)} className="mt-3 grid gap-2 sm:grid-cols-2">
              <Field label="Key *"><input name="key" required list="fact-keys" className="input" /></Field>
              <datalist id="fact-keys">{["employees", "revenue_estimate", "founded", "linkedin", "headquarters", "listed_exchange", "products"].map((k) => <option key={k} value={k} />)}</datalist>
              <Field label="Value *"><input name="value" required className="input" /></Field>
              <Field label="Source URL *" wide><input name="source_url" type="url" required className="input" /></Field>
              <Field label="Confidence 0–1"><input name="confidence" type="number" min={0} max={1} step={0.05} className="input" /></Field>
              <label className="flex items-center gap-2 text-sm"><input type="checkbox" name="verified" /> Verified (stated by authoritative source)</label>
              <div><button className="btn">Add</button></div>
            </Form>
          </details>
        </Section>
      </div>

      <Section title={`Demand signals (${d.signals.length})`}>
        <SignalList signals={d.signals} />
        <details className="card p-4">
          <summary className="cursor-pointer text-sm font-medium">Add signal</summary>
          <SignalForm companyId={c.id} />
        </details>
      </Section>
    </div>
  );
}

function PublicationsTab({ pubs }: { pubs: Publication[] }) {
  const processed = pubs.filter((p) => p.status === "processed");
  const byCat = Object.groupBy(processed, (p) => p.category ?? "other");
  return (
    <div className="space-y-6">
      {Object.entries(byCat).map(([cat, list]) => {
        const years = list!.map((p) => p.year).filter((y): y is number => !!y).sort();
        const recurring = new Set(years).size >= 2;
        const last = years.at(-1);
        return (
          <Section key={cat} title={`${label(cat)} — ${list!.length} edition${list!.length > 1 ? "s" : ""}`}
            right={<span className="text-xs text-muted">
              {recurring ? `Recurring (${[...new Set(years)].join(", ")})` : "Single edition"}
              {last && ["annual_report", "sustainability_report"].includes(cat) && ` · next edition likely ${last + 1}`}
            </span>}>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
              {list!.map((p) => <PubCard key={p.id} p={p} />)}
            </div>
          </Section>
        );
      })}
      {!processed.length && <div className="card p-6 text-sm text-muted">No processed publications. Queue PDFs in Publication Intelligence or let an agent add them.</div>}
      {pubs.length > processed.length && (
        <p className="text-xs text-muted">{pubs.length - processed.length} more pending/failed/duplicate — see <Link className="text-accent" href="/discovery/publications">Publication Intelligence</Link>.</p>
      )}
    </div>
  );
}

function WebsiteTab({ d }: { d: Detail }) {
  return (
    <div className="space-y-6">
      {d.websites.map((w) => <WebsiteDetail key={w.id} w={w} />)}
      {!d.websites.length && <div className="card p-6 text-sm text-muted">No website audited yet.</div>}
      <details className="card p-4">
        <summary className="cursor-pointer text-sm font-medium">Audit a website</summary>
        <Form action={addWebsite.bind(null, d.company.id)} className="mt-3 flex flex-wrap gap-2">
          <input name="url" required placeholder={d.company.website ?? "https://…"} defaultValue={d.company.website ?? ""} aria-label="Website URL" className="input min-w-0 flex-1" />
          <button className="btn">Queue audit</button>
        </Form>
      </details>
    </div>
  );
}

async function WebsiteDetail({ w }: { w: Website }) {
  const { analyses } = await get<{ analyses: WebsiteAnalysis[] }>(`/websites/${w.id}`);
  const heuristic = analyses.find((a) => a.source === "heuristic");
  const m = (heuristic?.measured ?? {}) as Record<string, unknown>;
  const broken = (m.broken_links as { url: string; status: number }[] | undefined) ?? [];
  return (
    <Section title={w.url} right={
      <span className="flex items-center gap-2 text-xs text-muted">
        <StatusBadge s={w.status} /> audited {fmtDate(w.last_audit_at)}
        <Form action={reaudit.bind(null, w.id)}><button className="btn-ghost text-xs">Re-audit</button></Form>
      </span>}>
      {w.error && <p className="text-sm text-red-700 dark:text-red-400">{w.error}</p>}
      <div className="grid gap-4 lg:grid-cols-2">
        <div className="card space-y-3 p-4">
          <h3 className="text-xs font-medium uppercase tracking-wide text-muted">Measured (heuristic audit)</h3>
          <div className="grid grid-cols-2 gap-x-4 gap-y-1 text-sm">
            {Object.entries(heuristic?.scores ?? {}).map(([k, v]) => (
              <div key={k} className="flex items-center justify-between gap-2"><span className="capitalize text-muted">{label(k)}</span><Score v={v} /></div>
            ))}
          </div>
          <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-xs">
            {([["HTTPS", m.https ? "yes" : "no"], ["TTFB", `${m.ttfb_ms ?? "?"} ms`], ["Load", `${m.total_ms ?? "?"} ms`],
              ["HTML size", `${Math.round(Number(m.html_bytes ?? 0) / 1024)} KB`], ["Viewport meta", m.viewport_meta ? "yes" : "no"],
              ["Lang", (m.lang as string) || "missing"], ["H1 count", m.h1_count], ["Heading skips", m.heading_level_skips],
              ["Images missing alt", `${m.images_missing_alt ?? 0}/${m.images ?? 0}`], ["Inputs w/o label", m.inputs_missing_label],
              ["Contact link", m.has_contact_link ? "yes" : "no"], ["Copyright year", m.copyright_year ?? "—"],
              ["Links checked", m.links_checked], ["Broken links", broken.length]] as [string, unknown][]).map(([k, v]) => (
              <div key={k} className="flex justify-between gap-2 border-b border-border/60 py-0.5"><dt className="text-muted">{k}</dt><dd className="tabular-nums">{String(v ?? "—")}</dd></div>
            ))}
          </dl>
          {broken.length > 0 && <ul className="text-xs">{broken.map((b) => <li key={b.url}><Ext href={b.url} /> — HTTP {b.status || "error"}</li>)}</ul>}
          <p className="text-xs text-muted">Tech: {(w.tech.detected ?? []).join(", ") || "—"} {w.tech.server && `· server ${w.tech.server}`}</p>
        </div>
        <div className="space-y-3">
          <h3 className="text-xs font-medium uppercase tracking-wide text-muted">Analyses from engines & agents</h3>
          {analyses.filter((a) => a.source !== "heuristic").map((a) => (
            <div key={a.id} className="card space-y-2 p-4 text-sm">
              <div className="flex justify-between"><span className="font-medium capitalize">{a.source} {a.model && <span className="text-muted">· {a.model}</span>}</span><Score v={a.overall_score} /></div>
              <div className="flex flex-wrap gap-2 text-xs">{Object.entries(a.scores).map(([k, v]) => <Badge key={k}>{label(k)} {v}</Badge>)}</div>
              {a.ai_findings.length > 0 && <ul className="list-disc space-y-1 pl-4 text-xs">{a.ai_findings.map((f, i) => (
                <li key={i}><span className="font-medium">{f.area}</span> {f.issue} {f.recommendation && <span className="text-muted">→ {f.recommendation}</span>}</li>
              ))}</ul>}
              {/* eslint-disable-next-line @next/next/no-img-element */}
              {a.screenshots.map((s) => <img key={s} src={s} alt="Website screenshot" className="rounded border border-border" />)}
              <div className="text-xs text-muted">{a.created_by} · {fmtDate(a.created_at)}</div>
            </div>
          ))}
          {!analyses.some((a) => a.source !== "heuristic") && (
            <div className="card p-4 text-sm text-muted">Visual design & UX need screenshot review. Ask an agent (MCP <code>add_website_analysis</code>, source=ai) or attach Lighthouse/axe results.</div>
          )}
        </div>
      </div>
    </Section>
  );
}

async function OpportunitiesTab({ d }: { d: Detail }) {
  const s = await get<Settings>("/settings");
  return (
    <div className="space-y-4">
      {d.opportunities.map((o) => <OpportunityCard key={o.id} o={o} />)}
      {!d.opportunities.length && <div className="card p-6 text-sm text-muted">No opportunity assessed yet.</div>}
      <details className="card p-4">
        <summary className="cursor-pointer text-sm font-medium">Assess an opportunity manually</summary>
        <Form action={addOpportunity.bind(null, d.company.id)} className="mt-3 grid gap-2 sm:grid-cols-2">
          <Field label="Service category *">
            <select name="service_category" required className="input">
              {s.service_categories.map((c) => <option key={c} value={c}>{label(c)}</option>)}
            </select>
          </Field>
          <Field label="Recommended service"><input name="recommended_service" className="input" /></Field>
          <div className="grid grid-cols-2 gap-2 sm:col-span-2 sm:grid-cols-3">
            {s.dimensions.map((k) => (
              <Field key={k} label={`${label(k)} (0–100, weight ${s.config.weights[k]})`}>
                <input name={`dim_${k}`} type="number" min={0} max={100} defaultValue={50} required className="input" />
              </Field>
            ))}
          </div>
          <Field label="Identified need *" wide><input name="need" required className="input" /></Field>
          <Field label="Observed facts * (one per line)"><textarea name="facts" required rows={3} className="input" /></Field>
          <Field label="Inferences (one per line)"><textarea name="inferences" rows={3} className="input" /></Field>
          <Field label="Evidence * (one per line: URL | note)" wide><textarea name="evidence" required rows={2} placeholder="https://… | 2025 annual report, 240 pages of dense tables" className="input" /></Field>
          <Field label="Decision-maker"><input name="decision_maker" placeholder="Corporate Communications Manager" className="input" /></Field>
          <Field label="Confidence">
            <select name="confidence" className="input"><option>medium</option><option>low</option><option>high</option></select>
          </Field>
          <Field label="Suggested approach" wide><textarea name="approach" rows={2} className="input" /></Field>
          <Field label="Risks / objections (one per line)" wide><textarea name="risks" rows={2} className="input" /></Field>
          <div><button className="btn">Save assessment</button></div>
        </Form>
      </details>
    </div>
  );
}

function ContactsTab({ d }: { d: Detail }) {
  return (
    <div className="space-y-4">
      <ContactTable contacts={d.contacts} />
      <details className="card p-4">
        <summary className="cursor-pointer text-sm font-medium">Add contact</summary>
        <Form action={addContact.bind(null, d.company.id)} className="mt-3 grid gap-2 sm:grid-cols-2">
          <Field label="Name"><input name="name" className="input" /></Field>
          <Field label="Role"><input name="role" placeholder="Investor Relations Manager" className="input" /></Field>
          <Field label="Email (only if publicly listed)"><input name="email" type="email" className="input" /></Field>
          <Field label="LinkedIn"><input name="linkedin" type="url" className="input" /></Field>
          <Field label="Source URL * (where it is listed)" wide><input name="source_url" type="url" required className="input" /></Field>
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" name="verified" /> Verified</label>
          <div><button className="btn">Add</button></div>
        </Form>
      </details>
    </div>
  );
}

function OutreachTab({ d }: { d: Detail }) {
  return (
    <div className="space-y-4">
      {d.outreach.map((o) => (
        <OutreachCard key={o.id} o={{ ...o, company_name: d.company.name,
          contact_name: d.contacts.find((c) => c.id === o.contact_id)?.name ?? null,
          contact_email: d.contacts.find((c) => c.id === o.contact_id)?.email ?? null }} update={updateOutreach.bind(null, o.id)} />
      ))}
      {!d.outreach.length && <div className="card p-6 text-sm text-muted">No outreach yet.</div>}
      <details className="card p-4" open={!d.outreach.length && d.opportunities.length > 0}>
        <summary className="cursor-pointer text-sm font-medium">Write a draft</summary>
        <Form action={draftOutreach.bind(null, d.company.id)} className="mt-3 grid gap-2">
          <Field label="Contact">
            <select name="contact_id" className="input">
              <option value="">— none —</option>
              {d.contacts.map((c) => <option key={c.id} value={c.id}>{[c.name, c.role].filter(Boolean).join(" — ")}</option>)}
            </select>
          </Field>
          <Field label="Subject *"><input name="subject" required className="input" /></Field>
          <Field label="Body * (reference real observations, no invented praise or criticism)"><textarea name="body" required rows={8} className="input" /></Field>
          <Field label="Follow up on"><input name="follow_up_at" type="date" className="input w-48" /></Field>
          <div><button className="btn">Save draft</button></div>
        </Form>
      </details>
    </div>
  );
}
