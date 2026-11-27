import { get, type Run, type Settings } from "@/lib/api";
import { Form } from "@/components/form";
import { Field, fmtDate, label, PageHeader, Section, Table } from "@/components/ui";
import { runDiscovery, saveAutomation } from "@/app/actions";

export default async function Automation() {
  const [s, runs] = await Promise.all([get<Settings>("/settings"), get<Run[]>("/discovery/runs")]);
  const d = s.config.discovery;
  const api = (process.env.API_URL ?? "http://localhost:8090") + "/mcp";

  return (
    <div className="space-y-6">
      <PageHeader title="Automation" sub="Scheduled discovery, website change monitoring, and external agents over MCP." />

      <div className="grid gap-6 lg:grid-cols-2">
        <Section title="Scheduled publication discovery">
          <Form action={saveAutomation} className="card grid gap-3 p-4 sm:grid-cols-2">
            <label className="flex items-center gap-2 text-sm sm:col-span-2">
              <input type="checkbox" name="enabled" defaultChecked={d.enabled} /> Run discovery automatically
              {!s.brave_configured && <span className="text-xs text-amber-700 dark:text-amber-400">(needs BRAVE_API_KEY in backend/.env)</span>}
            </label>
            <Field label="Every (hours)"><input name="frequency_hours" type="number" min={1} defaultValue={d.frequency_hours} className="input" /></Field>
            <Field label="Max queries per run"><input name="max_queries" type="number" min={1} max={100} defaultValue={d.max_queries} className="input" /></Field>
            <fieldset className="grid gap-1 text-sm sm:col-span-2">
              <legend className="mb-1 text-xs text-muted">Publication types</legend>
              <div className="flex flex-wrap gap-x-4 gap-y-1">
                {s.publication_categories.map((c) => (
                  <label key={c} className="flex items-center gap-1.5 capitalize"><input type="checkbox" name="categories" value={c} defaultChecked={d.categories.includes(c)} />{label(c)}</label>
                ))}
              </div>
            </fieldset>
            <fieldset className="flex gap-4 text-sm">
              <legend className="mb-1 text-xs text-muted">Languages</legend>
              {[["en", "English"], ["id", "Indonesian"]].map(([v, l]) => (
                <label key={v} className="flex items-center gap-1.5"><input type="checkbox" name="languages" value={v} defaultChecked={d.languages.includes(v)} />{l}</label>
              ))}
            </fieldset>
            <Field label="Years (comma separated)"><input name="years" defaultValue={d.years.join(", ")} className="input" /></Field>
            <Field label="Keywords per query (comma separated: industries, countries, 'Tbk'…)" wide>
              <input name="keywords" defaultValue={(d.keywords ?? []).join(", ")} placeholder="Tbk, bank, mining, Indonesia" className="input" />
            </Field>
            <Field label="Results per query (≤20)"><input name="results_per_query" type="number" min={1} max={20} defaultValue={d.results_per_query} className="input" /></Field>
            <Field label="Re-audit websites every (days, 0 = off)"><input name="reaudit_days" type="number" min={0} defaultValue={s.config.websites.reaudit_days} className="input" /></Field>
            <div className="sm:col-span-2"><button className="btn">Save</button></div>
          </Form>
          {s.brave_configured && <Form action={runDiscovery}><button className="btn-ghost">Run now with these settings</button></Form>}
        </Section>

        <Section title="Agents (MCP)">
          <div className="card space-y-3 p-4 text-sm">
            <p>
              External agents connect to the backend&apos;s MCP endpoint with the <strong>agent token</strong> (<code>AGENT_TOKEN</code> in
              <code> backend/.env</code>). They can search, add companies, publications, websites, signals, sourced facts, contacts,
              opportunity assessments and outreach drafts, and view publication pages as images. Approving outreach, reviewing
              opportunities and changing settings stays with you.
            </p>
            <div>
              <div className="text-xs text-muted">Endpoint (streamable HTTP)</div>
              <code className="block break-all rounded bg-background p-2 text-xs">{api}</code>
            </div>
            <div>
              <div className="text-xs text-muted">Claude Code</div>
              <code className="block break-all rounded bg-background p-2 text-xs">
                claude mcp add --transport http okane {api} --header &quot;Authorization: Bearer $OKANE_AGENT_TOKEN&quot;
              </code>
            </div>
            <p className="text-xs text-muted">Example prompt: “Find 10 Indonesian listed companies whose 2025 sustainability report PDFs are public, add them, review the design of 5 pages each, and assess opportunities.”</p>
          </div>
        </Section>
      </div>

      <Section title="Discovery runs">
        <Table head={["Started", "Trigger", "Queries", "PDFs found", "New", "Result"]} empty="No runs yet."
          rows={runs.map((r) => [fmtDate(r.started_at), r.trigger, r.queries, r.found, r.inserted,
            r.error ? <span key="e" className="text-red-700 dark:text-red-400">{r.error}</span> : r.finished_at ? "done" : "running…"])} />
      </Section>
    </div>
  );
}
