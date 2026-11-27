import Link from "next/link";
import { get, qs, STATUSES, type Company, type Settings } from "@/lib/api";
import { Form } from "@/components/form";
import { Field, fmtDate, label, one, PageHeader, PriorityBadge, Score, StatusBadge, Table } from "@/components/ui";
import { createCompany } from "@/app/actions";

export function CompanyTable({ companies }: { companies: Company[] }) {
  return (
    <Table
      head={["Company", "Industry", "Location", "Size", "Opportunity", "Score", "Priority", "Source", "Latest signal", "Status", "Updated"]}
      empty="No companies match."
      rows={companies.map((c) => [
        <div key="n">
          <Link href={`/companies/${c.id}`} className="font-medium hover:text-accent">{c.name}</Link>
          {c.domain && c.domain !== c.name && <div className="text-xs text-muted">{c.domain}</div>}
        </div>,
        c.industry ?? "—",
        [c.city, c.country].filter(Boolean).join(", ") || "—",
        c.size_class ?? "—",
        <span key="c" className="capitalize">{label(c.category)}</span>,
        <Score key="s" v={c.score} />,
        <PriorityBadge key="p" p={c.priority} />,
        <span key="src" className="text-xs capitalize text-muted">{c.sources.join(", ") || "manual"}</span>,
        <span key="l" className="line-clamp-2 max-w-56">{c.latest_signal ?? "—"}</span>,
        <StatusBadge key="st" s={c.status} />,
        <span key="u" className="whitespace-nowrap text-muted">{fmtDate(c.updated_at)}</span>,
      ])}
    />
  );
}

const FILTERS = ["q", "industry", "country", "size", "category", "min_score", "priority", "source", "publication_type",
  "max_web_score", "signal_type", "status"] as const;

export async function Explorer({ title, sub, prospects, searchParams }: {
  title: string; sub: string; prospects: boolean; searchParams: Record<string, string | string[] | undefined>;
}) {
  const f = Object.fromEntries(FILTERS.map((k) => [k, one(searchParams[k])])) as Record<(typeof FILTERS)[number], string>;
  const [companies, settings] = await Promise.all([
    get<Company[]>(`/companies?${qs({ ...f, prospects: prospects ? "1" : undefined })}`),
    get<Settings>("/settings"),
  ]);
  const active = FILTERS.some((k) => f[k]);

  return (
    <div className="space-y-4">
      <PageHeader title={title} sub={sub} right={<span className="text-sm text-muted">{companies.length} results</span>} />

      <form className="card grid gap-2 p-3 sm:grid-cols-3 lg:grid-cols-6">
        <input name="q" defaultValue={f.q} placeholder="Search name or domain" aria-label="Search" className="input sm:col-span-2" />
        <input name="industry" defaultValue={f.industry} placeholder="Industry" aria-label="Industry" className="input" />
        <input name="country" defaultValue={f.country} placeholder="Country" aria-label="Country" className="input" />
        <input name="size" defaultValue={f.size} placeholder="Company size" aria-label="Company size" className="input" />
        <select name="category" defaultValue={f.category} aria-label="Service category" className="input">
          <option value="">Any service</option>
          {settings.service_categories.map((c) => <option key={c} value={c}>{label(c)}</option>)}
        </select>
        <select name="priority" defaultValue={f.priority} aria-label="Priority" className="input">
          <option value="">Any priority</option>
          {["high", "medium", "low"].map((p) => <option key={p}>{p}</option>)}
        </select>
        <input name="min_score" type="number" min={0} max={100} defaultValue={f.min_score} placeholder="Min score" aria-label="Minimum lead score" className="input" />
        <select name="source" defaultValue={f.source} aria-label="Discovery source" className="input">
          <option value="">Any source</option>
          {["publication", "website", "demand"].map((s) => <option key={s}>{s}</option>)}
        </select>
        <select name="publication_type" defaultValue={f.publication_type} aria-label="Publication type" className="input">
          <option value="">Any publication</option>
          {settings.publication_categories.map((c) => <option key={c} value={c}>{label(c)}</option>)}
        </select>
        <input name="max_web_score" type="number" min={0} max={100} defaultValue={f.max_web_score} placeholder="Website score ≤" aria-label="Maximum website score" className="input" />
        <input name="signal_type" defaultValue={f.signal_type} placeholder="Signal type" aria-label="Demand signal type" className="input" />
        <select name="status" defaultValue={f.status} aria-label="Outreach status" className="input">
          <option value="">Any status</option>
          {STATUSES.map((s) => <option key={s}>{s}</option>)}
        </select>
        <div className="flex gap-2 lg:col-span-1">
          <button className="btn">Filter</button>
          {active && <Link href="?" className="btn-ghost">Clear</Link>}
        </div>
      </form>

      {!prospects && (
        <details className="card p-4">
          <summary className="cursor-pointer text-sm font-medium">Add company</summary>
          <Form action={createCompany} className="mt-3 grid gap-2 sm:grid-cols-2">
            <Field label="Company name *"><input name="name" required className="input" /></Field>
            <Field label="Website (dedup key)"><input name="website" placeholder="acme.co.id" className="input" /></Field>
            <Field label="Industry"><input name="industry" className="input" /></Field>
            <Field label="Size class"><input name="size_class" placeholder="SME, enterprise…" className="input" /></Field>
            <Field label="City"><input name="city" className="input" /></Field>
            <Field label="Country"><input name="country" className="input" /></Field>
            <Field label="Description" wide><textarea name="description" rows={2} className="input" /></Field>
            <div><button className="btn">Save</button></div>
          </Form>
        </details>
      )}

      <CompanyTable companies={companies} />
    </div>
  );
}
