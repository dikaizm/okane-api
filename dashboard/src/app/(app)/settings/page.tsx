import { get, type Settings } from "@/lib/api";
import { Form } from "@/components/form";
import { Field, label, PageHeader, Section } from "@/components/ui";
import { logout, saveScoring } from "@/app/actions";

export default async function SettingsPage() {
  const s = await get<Settings>("/settings");
  const c = s.config;
  const total = s.dimensions.reduce((n, k) => n + (c.weights[k] ?? 0), 0);

  return (
    <div className="max-w-3xl space-y-6">
      <PageHeader title="Settings" />
      <Form action={saveScoring} className="space-y-6">
        <Section title="Lead scoring weights">
          <div className="card grid gap-3 p-4 sm:grid-cols-3">
            {s.dimensions.map((k) => (
              <Field key={k} label={`${label(k)} (${total ? Math.round(((c.weights[k] ?? 0) / total) * 100) : 0}%)`}>
                <input name={`w_${k}`} type="number" min={0} step={1} defaultValue={c.weights[k]} className="input" />
              </Field>
            ))}
            <p className="text-xs text-muted sm:col-span-3">
              Score = weighted mean of the 0–100 dimension scores agents/you give each opportunity. Saving re-scores every
              opportunity. Company size is deliberately not a dimension.
            </p>
          </div>
        </Section>
        <Section title="Priority thresholds">
          <div className="card grid gap-3 p-4 sm:grid-cols-3">
            <Field label="High ≥"><input name="high" type="number" min={1} max={100} defaultValue={c.priority.high} className="input" /></Field>
            <Field label="Medium ≥"><input name="medium" type="number" min={0} max={99} defaultValue={c.priority.medium} className="input" /></Field>
            <Field label="Min lead score (agents skip below)"><input name="min_lead_score" type="number" min={0} max={100} defaultValue={c.min_lead_score} className="input" /></Field>
          </div>
        </Section>
        <Section title="Targets (guidance for agents & discovery)">
          <div className="card grid gap-3 p-4 sm:grid-cols-2">
            <Field label="Industries (comma separated)"><input name="industries" defaultValue={(c.targets.industries ?? []).join(", ")} className="input" /></Field>
            <Field label="Countries"><input name="countries" defaultValue={(c.targets.countries ?? []).join(", ")} className="input" /></Field>
            <Field label="Preferred company sizes"><input name="company_sizes" defaultValue={(c.targets.company_sizes ?? []).join(", ")} className="input" /></Field>
            <fieldset className="text-sm sm:col-span-2">
              <legend className="mb-1 text-xs text-muted">Services offered</legend>
              <div className="grid gap-1 sm:grid-cols-2">
                {s.service_categories.map((k) => (
                  <label key={k} className="flex items-center gap-1.5 capitalize">
                    <input type="checkbox" name="services" value={k} defaultChecked={!c.targets.services?.length || c.targets.services.includes(k)} />{label(k)}
                  </label>
                ))}
              </div>
            </fieldset>
          </div>
        </Section>
        <button className="btn">Save settings</button>
      </Form>
      <form action={logout}><button className="btn-ghost">Sign out</button></form>
    </div>
  );
}
