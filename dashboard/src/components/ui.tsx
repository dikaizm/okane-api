import Link from "next/link";
import type { ReactNode } from "react";

export const label = (s?: string | null) => (s ? s.replaceAll("_", " ") : "—");

export const fmtDate = (s?: string | null) =>
  s ? new Date(s).toLocaleDateString("en-GB", { day: "2-digit", month: "short", year: "numeric" }) : "—";

export const one = (v: string | string[] | undefined) => (typeof v === "string" ? v : "");

export function PageHeader({ title, sub, right }: { title: string; sub?: ReactNode; right?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
        {sub && <p className="mt-0.5 text-sm text-muted">{sub}</p>}
      </div>
      {right}
    </div>
  );
}

export function Section({ title, right, children }: { title: string; right?: ReactNode; children: ReactNode }) {
  return (
    <section className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-sm font-medium">{title}</h2>
        {right}
      </div>
      {children}
    </section>
  );
}

export function Table({ head, rows, empty = "Nothing here yet." }: { head: string[]; rows: ReactNode[][]; empty?: string }) {
  if (!rows.length) return <div className="card p-6 text-sm text-muted">{empty}</div>;
  return (
    <div className="card overflow-x-auto">
      <table className="w-full text-sm">
        <thead className="border-b border-border">
          <tr>{head.map((h) => <th key={h} className="th">{h}</th>)}</tr>
        </thead>
        <tbody className="divide-y divide-border">
          {rows.map((r, i) => (
            <tr key={i} className="hover:bg-background/60">
              {r.map((c, j) => <td key={j} className="td">{c}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const tones = {
  strong: "bg-accent text-white dark:text-black border-transparent",
  outline: "border-accent text-accent",
  muted: "border-border text-muted",
  ok: "border-emerald-600/40 text-emerald-700 dark:text-emerald-400",
  warn: "border-amber-600/40 text-amber-700 dark:text-amber-400",
  bad: "border-red-600/40 text-red-700 dark:text-red-400",
};

export function Badge({ children, tone = "muted" }: { children: ReactNode; tone?: keyof typeof tones }) {
  return (
    <span className={`inline-flex items-center whitespace-nowrap rounded border px-1.5 py-0.5 text-xs font-medium capitalize ${tones[tone]}`}>
      {children}
    </span>
  );
}

export function PriorityBadge({ p }: { p: string | null }) {
  if (!p) return <span className="text-muted">—</span>;
  return <Badge tone={p === "high" ? "strong" : p === "medium" ? "outline" : "muted"}>{p}</Badge>;
}

const statusTone: Record<string, keyof typeof tones> = {
  processed: "ok", audited: "ok", accepted: "ok", won: "ok", sent: "ok", replied: "ok", approved: "outline",
  pending: "warn", processing: "warn", auditing: "warn", draft: "muted",
  failed: "bad", rejected: "bad", lost: "bad", duplicate: "muted",
};

export function StatusBadge({ s }: { s: string }) {
  return <Badge tone={statusTone[s] ?? "muted"}>{label(s)}</Badge>;
}

/** 0–100 score with a thin bar; text carries the value, bar is secondary. */
export function Score({ v }: { v: number | null | undefined }) {
  if (v == null) return <span className="text-muted">—</span>;
  return (
    <span className="inline-flex items-center gap-2 tabular-nums">
      <span className="w-7 text-right font-medium">{v}</span>
      <span className="h-1.5 w-12 rounded-full bg-border">
        <span className="block h-1.5 rounded-full bg-accent" style={{ width: `${v}%` }} />
      </span>
    </span>
  );
}

export function Tabs({ base, tabs, current }: { base: string; tabs: [string, string][]; current: string }) {
  return (
    <nav className="flex gap-1 overflow-x-auto border-b border-border">
      {tabs.map(([key, name]) => (
        <Link
          key={key}
          href={`${base}?tab=${key}`}
          className={`-mb-px shrink-0 border-b-2 px-3 py-2 text-sm ${
            key === current ? "border-accent font-medium text-foreground" : "border-transparent text-muted hover:text-foreground"
          }`}
        >
          {name}
        </Link>
      ))}
    </nav>
  );
}

export function Field({ label: l, children, wide }: { label: string; children: ReactNode; wide?: boolean }) {
  return (
    <label className={`grid gap-1 text-xs text-muted ${wide ? "sm:col-span-2" : ""}`}>
      {l}
      {children}
    </label>
  );
}

export function Ext({ href, children }: { href: string; children?: ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className="break-all text-accent hover:underline">
      {children ?? href}
    </a>
  );
}

export function Stat({ label: l, value, href }: { label: string; value: ReactNode; href?: string }) {
  const body = (
    <>
      <div className="text-xs text-muted">{l}</div>
      <div className="mt-1 text-2xl font-semibold tabular-nums">{value}</div>
    </>
  );
  return href ? <Link href={href} className="card block p-4 hover:border-accent">{body}</Link> : <div className="card p-4">{body}</div>;
}
