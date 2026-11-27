import { get, qs, type Company, type Signal } from "@/lib/api";
import { SignalForm, SignalList } from "@/components/records";
import { one, PageHeader, Section } from "@/components/ui";

export default async function Demand({ searchParams }: PageProps<"/discovery/demand">) {
  const sp = await searchParams;
  const f = { kind: one(sp.kind), type: one(sp.type), q: one(sp.q) };
  const [signals, companies] = await Promise.all([get<Signal[]>(`/signals?${qs(f)}`), get<Company[]>("/companies?limit=500")]);

  return (
    <div className="space-y-6">
      <PageHeader title="Demand Intelligence"
        sub="Direct demand (hiring designers, tenders, RFPs) and indirect signals (rebrand, expansion, new reporting duties). Every signal cites its source." />

      <details className="card p-4">
        <summary className="cursor-pointer text-sm font-medium">Record a signal</summary>
        <SignalForm companyId={null} companies={companies.map((c) => ({ id: c.id, name: c.name }))} />
      </details>

      <Section title={`Signals (${signals.length})`}>
        <form className="flex flex-wrap gap-2">
          <input name="q" defaultValue={f.q} placeholder="Search title, evidence, company" aria-label="Search" className="input min-w-0 flex-1" />
          <select name="kind" defaultValue={f.kind} aria-label="Kind" className="input">
            <option value="">Direct + indirect</option>
            <option value="direct">Direct</option>
            <option value="indirect">Indirect</option>
          </select>
          <input name="type" defaultValue={f.type} placeholder="Type" aria-label="Signal type" className="input w-40" />
          <button className="btn">Filter</button>
        </form>
        <SignalList signals={signals} showCompany />
      </Section>
    </div>
  );
}
