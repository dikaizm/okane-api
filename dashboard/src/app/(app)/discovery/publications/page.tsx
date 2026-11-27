import Link from "next/link";
import { fileURL, get, qs, type Publication, type Run, type Settings } from "@/lib/api";
import { Form } from "@/components/form";
import { Ext, Field, fmtDate, label, one, PageHeader, Score, Section, StatusBadge, Table } from "@/components/ui";
import { addPublication, runDiscovery } from "@/app/actions";

export default async function Publications({ searchParams }: PageProps<"/discovery/publications">) {
  const sp = await searchParams;
  const f = { status: one(sp.status), category: one(sp.category), q: one(sp.q), unassigned: one(sp.unassigned) };
  const [pubs, settings, runs] = await Promise.all([
    get<Publication[]>(`/publications?${qs(f)}`), get<Settings>("/settings"), get<Run[]>("/discovery/runs"),
  ]);
  const d = settings.config.discovery;

  return (
    <div className="space-y-6">
      <PageHeader title="Publication Intelligence"
        sub="Corporate PDFs (annual, sustainability, company profiles…) — downloaded, classified, linked to companies, rendered for design review." />

      <div className="grid gap-4 lg:grid-cols-2">
        <div className="card space-y-3 p-4">
          <h2 className="text-sm font-medium">Add a PDF</h2>
          <Form action={addPublication} className="grid gap-2 sm:grid-cols-2">
            <Field label="Public PDF URL *" wide><input name="url" type="url" required placeholder="https://company.com/ir/annual-report-2025.pdf" className="input" /></Field>
            <Field label="Category (auto if empty)">
              <select name="category" className="input">
                <option value="">auto-detect</option>
                {settings.publication_categories.map((c) => <option key={c} value={c}>{label(c)}</option>)}
              </select>
            </Field>
            <Field label="Year (auto if empty)"><input name="year" type="number" min={2000} max={2100} className="input" /></Field>
            <div><button className="btn">Queue</button></div>
          </Form>
        </div>
        <div className="card space-y-3 p-4">
          <h2 className="text-sm font-medium">Search discovery</h2>
          <p className="text-xs text-muted">
            {label(d.categories.join(", "))} · {d.languages.join("/")} · {d.years.join(", ")}
            {d.keywords?.length ? ` · ${d.keywords.join(", ")}` : ""} · ≤{d.max_queries} queries.{" "}
            <Link href="/automation" className="text-accent">Configure</Link>
          </p>
          {settings.brave_configured ? (
            <Form action={runDiscovery}><button className="btn">Run discovery now</button></Form>
          ) : (
            <p className="text-sm">
              Set <code>BRAVE_API_KEY</code> in <code>backend/.env</code> to search automatically. Until then, agents can find PDFs
              with their own web search and submit them via MCP <code>add_publication</code>.
            </p>
          )}
          {runs[0] && (
            <p className="text-xs text-muted">
              Last run {fmtDate(runs[0].started_at)} ({runs[0].trigger}): {runs[0].queries} queries, {runs[0].found} PDFs found, {runs[0].inserted} new
              {runs[0].error && <span className="block text-red-700 dark:text-red-400">{runs[0].error}</span>}
            </p>
          )}
        </div>
      </div>

      <Section title={`Publications (${pubs.length})`}>
        <form className="flex flex-wrap gap-2">
          <input name="q" defaultValue={f.q} placeholder="Search title, URL, company" aria-label="Search" className="input min-w-0 flex-1" />
          <select name="category" defaultValue={f.category} aria-label="Category" className="input">
            <option value="">Any category</option>
            {settings.publication_categories.concat("other").map((c) => <option key={c} value={c}>{label(c)}</option>)}
          </select>
          <select name="status" defaultValue={f.status} aria-label="Status" className="input">
            <option value="">Any status</option>
            {["pending", "processing", "processed", "failed", "duplicate"].map((s) => <option key={s}>{s}</option>)}
          </select>
          <label className="flex items-center gap-1.5 text-sm"><input type="checkbox" name="unassigned" value="1" defaultChecked={!!f.unassigned} /> Unassigned only</label>
          <button className="btn">Filter</button>
        </form>
        <Table head={["", "Publication", "Company", "Category", "Year", "Pages", "Design", "Status", "Found"]}
          empty="No publications yet."
          rows={pubs.map((p) => [
            p.status === "processed"
              // eslint-disable-next-line @next/next/no-img-element
              ? <img key="t" src={fileURL(`/files/publications/${p.id}/pages/1`, 120)} alt="" loading="lazy" className="h-14 w-10 rounded-sm border border-border object-cover object-top" />
              : <div key="t" className="h-14 w-10 rounded-sm border border-dashed border-border" />,
            <div key="n" className="max-w-80">
              <Link href={`/discovery/publications/${p.id}`} className="line-clamp-2 font-medium hover:text-accent">{p.title ?? p.search_title ?? p.url}</Link>
              <div className="truncate text-xs"><Ext href={p.url} /></div>
              {p.error && <div className="text-xs text-red-700 dark:text-red-400">{p.error}</div>}
            </div>,
            p.company_id ? <Link key="c" href={`/companies/${p.company_id}?tab=publications`} className="hover:text-accent">{p.company_name}</Link>
              : <span key="c" className="text-muted">{p.status === "processed" ? "Unassigned" : "—"}</span>,
            <span key="cat" className="capitalize">{label(p.category)}</span>,
            p.year ?? "—", p.page_count ?? "—", <Score key="s" v={p.design_score} />, <StatusBadge key="st" s={p.status} />,
            <span key="d" className="whitespace-nowrap text-muted">{fmtDate(p.discovered_at)}</span>,
          ])} />
      </Section>
    </div>
  );
}
