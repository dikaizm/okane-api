import Link from "next/link";
import { get, STATUSES, type Company, type Stats } from "@/lib/api";
import { HBar, Histogram, Trend } from "@/components/charts";
import { PageHeader, Section, Stat } from "@/components/ui";
import { CompanyTable } from "./explorer";

export default async function Overview() {
  const [s, top] = await Promise.all([get<Stats>("/stats"), get<Company[]>("/companies?prospects=1&limit=8")]);
  const max = Math.max(1, ...Object.values(s.pipeline).map(Number));
  const p = s.pipeline;

  return (
    <div className="space-y-6">
      <PageHeader title="Overview" sub="Which companies might need your services, why, and when to approach them." />

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 xl:grid-cols-8">
        <Stat label="Companies" value={s.companies} href="/companies" />
        <Stat label="Publications" value={s.publications} href="/discovery/publications" />
        <Stat label="Pubs analyzed" value={s.publications_analyzed} href="/discovery/publications" />
        <Stat label="Websites audited" value={s.websites} href="/discovery/websites" />
        <Stat label="New signals (7d)" value={s.new_signals_7d} href="/discovery/demand" />
        <Stat label="High priority" value={s.high_priority} href="/prospects?priority=high" />
        <Stat label="Awaiting review" value={s.pending_review} href="/opportunities?review_status=pending" />
        <Stat label="Drafts to approve" value={s.drafts} href="/outreach?status=draft" />
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <section className="card p-4">
          <h2 className="mb-3 text-sm font-medium">Pipeline</h2>
          <div className="space-y-1.5">
            {STATUSES.map((st) => {
              const n = p[st] ?? 0;
              return (
                <Link key={st} href={`/companies?status=${st}`} className="flex items-center gap-3 text-sm hover:opacity-80">
                  <span className="w-24 shrink-0 capitalize text-muted">{st}</span>
                  <span className="h-2 flex-1 rounded-full bg-border">
                    <span className="block h-2 rounded-full bg-accent" style={{ width: `${(n / max) * 100}%` }} />
                  </span>
                  <span className="w-8 text-right tabular-nums">{n}</span>
                </Link>
              );
            })}
          </div>
          <p className="mt-3 text-xs text-muted">
            Contacted {(p.contacted ?? 0) + (p.replied ?? 0) + (p.meeting ?? 0) + (p.proposal ?? 0) + (p.won ?? 0) + (p.lost ?? 0)} ·
            Replied {(p.replied ?? 0) + (p.meeting ?? 0) + (p.proposal ?? 0)} · Meetings {p.meeting ?? 0} · Won {p.won ?? 0} · Lost {p.lost ?? 0}
          </p>
        </section>
        <section className="card p-4">
          <h2 className="mb-1 text-sm font-medium">Opportunity score distribution</h2>
          <Histogram data={s.score_histogram} />
        </section>
      </div>

      <section className="card p-4">
        <h2 className="mb-1 text-sm font-medium">Discovery trend (per week)</h2>
        <Trend data={s.discovery_trend} />
      </section>

      <div className="grid gap-4 lg:grid-cols-3">
        <section className="card p-4"><h2 className="mb-1 text-sm font-medium">Companies by industry</h2><HBar data={s.by_industry} /></section>
        <section className="card p-4"><h2 className="mb-1 text-sm font-medium">Companies by country</h2><HBar data={s.by_country} /></section>
        <section className="card p-4"><h2 className="mb-1 text-sm font-medium">Opportunities by service</h2><HBar data={s.by_category} /></section>
      </div>

      <Section title="Top prospects" right={<Link href="/prospects" className="text-sm text-accent">View all →</Link>}>
        <CompanyTable companies={top} />
      </Section>
    </div>
  );
}
