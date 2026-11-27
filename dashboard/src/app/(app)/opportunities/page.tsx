import Link from "next/link";
import { get, qs, type Opportunity, type Settings } from "@/lib/api";
import { OpportunityCard } from "@/components/records";
import { label, one, PageHeader } from "@/components/ui";

export default async function Opportunities({ searchParams }: PageProps<"/opportunities">) {
  const sp = await searchParams;
  const f = { review_status: one(sp.review_status), priority: one(sp.priority), category: one(sp.category), all: one(sp.all) };
  const [opps, settings] = await Promise.all([get<Opportunity[]>(`/opportunities?${qs(f)}`), get<Settings>("/settings")]);

  return (
    <div className="space-y-5">
      <PageHeader title="Opportunities"
        sub={<>Evidence-backed assessments from agents and humans. Scores are computed from dimension scores × <Link href="/settings" className="text-accent">your weights</Link>.</>} />
      <form className="flex flex-wrap gap-2">
        <select name="review_status" defaultValue={f.review_status} aria-label="Review status" className="input">
          <option value="">Any review</option>
          {["pending", "accepted", "rejected"].map((s) => <option key={s}>{s}</option>)}
        </select>
        <select name="priority" defaultValue={f.priority} aria-label="Priority" className="input">
          <option value="">Any priority</option>
          {["high", "medium", "low"].map((s) => <option key={s}>{s}</option>)}
        </select>
        <select name="category" defaultValue={f.category} aria-label="Service" className="input">
          <option value="">Any service</option>
          {settings.service_categories.map((c) => <option key={c} value={c}>{label(c)}</option>)}
        </select>
        <label className="flex items-center gap-1.5 text-sm"><input type="checkbox" name="all" value="1" defaultChecked={!!f.all} /> Include history</label>
        <button className="btn">Filter</button>
      </form>
      <div className="space-y-3">
        {opps.map((o) => <OpportunityCard key={o.id} o={o} showCompany />)}
        {!opps.length && <div className="card p-6 text-sm text-muted">No opportunities. Agents record them via MCP <code>add_opportunity</code>, or assess one from a company page.</div>}
      </div>
    </div>
  );
}
