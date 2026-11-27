import Link from "next/link";
import { Fragment } from "react";
import { notFound } from "next/navigation";
import { fileURL, ApiError, get, type Company, type Publication, type PublicationAnalysis, type Settings } from "@/lib/api";
import { Form } from "@/components/form";
import { PubCard } from "@/components/records";
import { Badge, Ext, Field, fmtDate, label, one, Score, Section, StatusBadge } from "@/components/ui";
import { correctPublication } from "@/app/actions";

type Detail = { publication: Publication; text_excerpt: string | null; analyses: PublicationAnalysis[]; history: Publication[] };

export default async function PublicationPage({ params, searchParams }: PageProps<"/discovery/publications/[id]">) {
  const { id } = await params;
  const show = Number(one((await searchParams).pages)) || 12;
  const [d, settings, companies] = await Promise.all([
    get<Detail>(`/publications/${id}`).catch((e) => {
      if (e instanceof ApiError && e.status === 404) notFound();
      throw e;
    }),
    get<Settings>("/settings"),
    get<Company[]>("/companies?limit=500"),
  ]);
  const p = d.publication;
  const pages = Array.from({ length: Math.min(p.page_count ?? 0, show) }, (_, i) => i + 1);
  const flagged = new Set(d.analyses.flatMap((a) => a.page_findings.map((f) => f.page)));

  return (
    <div className="space-y-6">
      <div>
        <Link href="/discovery/publications" className="text-xs text-muted hover:text-foreground">← Publications</Link>
        <h1 className="text-xl font-semibold tracking-tight">{p.title ?? p.url}</h1>
        <div className="mt-1 flex flex-wrap items-center gap-2 text-sm text-muted">
          <StatusBadge s={p.status} />
          <span className="capitalize">{label(p.category)}</span> · {p.year ?? "year?"} · {p.page_count ?? "?"} {p.page_count === 1 ? "page" : "pages"}
          {p.size_bytes && ` · ${p.size_bytes > 1048576 ? `${(p.size_bytes / 1048576).toFixed(1)} MB` : `${Math.ceil(p.size_bytes / 1024)} KB`}`}
          {p.company_id && <>· <Link href={`/companies/${p.company_id}?tab=publications`} className="text-accent">{p.company_name}</Link></>}
        </div>
        <div className="mt-1 flex flex-wrap gap-3 text-xs">
          <Ext href={p.url}>Original source</Ext>
          {p.status === "processed" && <a href={fileURL(`/files/publications/${p.id}/file`)} target="_blank" rel="noreferrer" className="text-accent">Stored copy (PDF)</a>}
          {p.source_query && <span className="text-muted">found via <code>{p.source_query}</code></span>}
        </div>
        {p.error && <p className="mt-2 text-sm text-red-700 dark:text-red-400">{p.error}</p>}
        {p.duplicate_of && <p className="mt-2 text-sm">Identical file to <Link className="text-accent" href={`/discovery/publications/${p.duplicate_of}`}>publication #{p.duplicate_of}</Link>.</p>}
      </div>

      {p.status === "processed" && (
        <Section title="Pages" right={(p.page_count ?? 0) > show && <Link href={`?pages=${p.page_count}`} className="text-xs text-accent">Show all {p.page_count}</Link>}>
          <div className="grid grid-cols-3 gap-2 sm:grid-cols-4 lg:grid-cols-6">
            {pages.map((n) => (
              <a key={n} href={fileURL(`/files/publications/${p.id}/pages/${n}`, 1600)} target="_blank" rel="noreferrer"
                className={`card block overflow-hidden hover:border-accent ${flagged.has(n) ? "border-amber-500" : ""}`}>
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={fileURL(`/files/publications/${p.id}/pages/${n}`, 360)} alt={`Page ${n}`} loading="lazy" className="aspect-[3/4] w-full bg-background object-contain" />
                <div className="border-t border-border px-2 py-1 text-xs text-muted">p. {n}{flagged.has(n) && " · finding"}</div>
              </a>
            ))}
          </div>
        </Section>
      )}

      <div className="grid gap-6 lg:grid-cols-2">
        <Section title={`Design analyses (${d.analyses.length})`}>
          {d.analyses.map((a) => (
            <div key={a.id} className="card space-y-2 p-4 text-sm">
              <div className="flex items-center justify-between"><span className="text-xs text-muted">{a.model} · {a.created_by} · {fmtDate(a.created_at)}</span><Score v={a.overall_score} /></div>
              <div className="flex flex-wrap gap-1">{Object.entries(a.scores).map(([k, v]) => <Badge key={k}>{label(k)} {v}</Badge>)}</div>
              <ul className="space-y-1.5">
                {a.page_findings.map((f, i) => (
                  <li key={i} className="border-l-2 border-border pl-2">
                    <span className="font-medium">p. {f.page ?? "?"}</span> {f.issue}
                    {f.severity && <Badge tone={f.severity === "high" ? "bad" : f.severity === "medium" ? "warn" : "muted"}>{f.severity}</Badge>}
                    {f.evidence && <div className="text-xs text-muted">{f.evidence}</div>}
                  </li>
                ))}
              </ul>
            </div>
          ))}
          {!d.analyses.length && (
            <div className="card p-4 text-sm text-muted">
              Not analyzed yet. Ask an agent with vision to call <code>get_publication_pages</code> (cover + internal pages) and then
              <code> add_publication_analysis</code>.
            </div>
          )}
        </Section>

        <div className="space-y-6">
          <Section title="Correct classification">
            <Form action={correctPublication.bind(null, p.id)} className="card grid gap-2 p-4 sm:grid-cols-2">
              <Field label="Company" wide>
                <select name="company_id" defaultValue={p.company_id ?? ""} className="input">
                  <option value="">— unassigned —</option>
                  {companies.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                </select>
              </Field>
              <Field label="Category">
                <select name="category" defaultValue={p.category ?? ""} className="input">
                  {settings.publication_categories.concat("other").map((c) => <option key={c} value={c}>{label(c)}</option>)}
                </select>
              </Field>
              <Field label="Year"><input name="year" type="number" defaultValue={p.year ?? ""} className="input" /></Field>
              <Field label="Title" wide><input name="title" defaultValue={p.title ?? ""} className="input" /></Field>
              <div><button className="btn">Save</button></div>
            </Form>
          </Section>

          {d.history.length > 1 && (
            <Section title="Publication history (same company)">
              <div className="grid grid-cols-3 gap-2">{d.history.map((h) => <PubCard key={h.id} p={h} />)}</div>
            </Section>
          )}

          {d.text_excerpt && (
            <details className="card p-4">
              <summary className="cursor-pointer text-sm font-medium">Extracted text (first pages)</summary>
              <pre className="mt-2 max-h-96 overflow-auto whitespace-pre-wrap text-xs text-muted">{d.text_excerpt}</pre>
            </details>
          )}
          {Object.keys(p.meta).length > 0 && (
            <details className="card p-4">
              <summary className="cursor-pointer text-sm font-medium">PDF metadata</summary>
              <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 text-xs">
                {Object.entries(p.meta).map(([k, v]) => <Fragment key={k}><dt className="text-muted">{k}</dt><dd className="break-all">{v}</dd></Fragment>)}
              </dl>
            </details>
          )}
        </div>
      </div>
    </div>
  );
}
