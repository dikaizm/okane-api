import Link from "next/link";
import { get, qs, type Website } from "@/lib/api";
import { Form } from "@/components/form";
import { Ext, fmtDate, label, one, PageHeader, Score, Section, StatusBadge, Table } from "@/components/ui";
import { addWebsite } from "@/app/actions";

export default async function Websites({ searchParams }: PageProps<"/discovery/websites">) {
  const sp = await searchParams;
  const f = { q: one(sp.q), status: one(sp.status), max_score: one(sp.max_score) };
  const sites = await get<Website[]>(`/websites?${qs(f)}`);
  const dims = ["technical", "accessibility_basic", "content_basics", "freshness"];

  return (
    <div className="space-y-6">
      <PageHeader title="Website Intelligence"
        sub="Measured audits (speed, HTTPS, broken links, accessibility basics, freshness). Visual/UX judgement comes from vision agents, never invented." />

      <div className="card p-4">
        <h2 className="mb-2 text-sm font-medium">Audit a website</h2>
        <Form action={addWebsite.bind(null, null)} className="flex flex-wrap gap-2">
          <input name="url" required placeholder="acme.co.id" aria-label="Website" className="input min-w-0 flex-1" />
          <input name="name" placeholder="Company name (if new)" aria-label="Company name" className="input" />
          <button className="btn">Queue audit</button>
        </Form>
      </div>

      <Section title={`Websites (${sites.length}) — weakest first`}>
        <form className="flex flex-wrap gap-2">
          <input name="q" defaultValue={f.q} placeholder="Search URL or company" aria-label="Search" className="input min-w-0 flex-1" />
          <input name="max_score" type="number" min={0} max={100} defaultValue={f.max_score} placeholder="Score ≤" aria-label="Maximum score" className="input w-28" />
          <select name="status" defaultValue={f.status} aria-label="Status" className="input">
            <option value="">Any status</option>
            {["pending", "auditing", "audited", "failed"].map((s) => <option key={s}>{s}</option>)}
          </select>
          <button className="btn">Filter</button>
        </form>
        <Table head={["Company", "Website", "Overall", ...dims.map(label), "Tech", "Status", "Audited"]}
          empty="No websites yet."
          rows={sites.map((w) => [
            w.company_id ? <Link key="c" href={`/companies/${w.company_id}?tab=website`} className="font-medium hover:text-accent">{w.company_name}</Link> : "—",
            <span key="u" className="text-xs"><Ext href={w.url} /></span>,
            <Score key="o" v={w.overall_score} />,
            ...dims.map((k) => <Score key={k} v={w.scores?.[k]} />),
            <span key="t" className="line-clamp-2 max-w-44 text-xs text-muted">{(w.tech.detected ?? []).join(", ") || "—"}</span>,
            <span key="s" title={w.error ?? ""}><StatusBadge s={w.status} /></span>,
            <span key="d" className="whitespace-nowrap text-muted">{fmtDate(w.last_audit_at)}</span>,
          ])} />
      </Section>
    </div>
  );
}
