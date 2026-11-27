import Link from "next/link";
import { fileURL, type Contact, type Opportunity, type Outreach, type Publication, type Signal } from "@/lib/api";
import { addSignal, reviewOpportunity, type State } from "@/app/actions";
import { Form } from "./form";
import { Badge, Ext, Field, fmtDate, label, PriorityBadge, Score, StatusBadge, Table } from "./ui";

export function SignalList({ signals, showCompany }: { signals: Signal[]; showCompany?: boolean }) {
  if (!signals.length) return <div className="card p-6 text-sm text-muted">No demand signals recorded.</div>;
  return (
    <div className="space-y-2">
      {signals.map((s) => (
        <div key={s.id} className="card p-3 text-sm">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <span className="font-medium">
              {showCompany && <><Link href={`/companies/${s.company_id}`} className="hover:text-accent">{s.company_name}</Link> · </>}
              {s.title}
            </span>
            <span className="flex flex-wrap items-center gap-1.5 text-xs text-muted">
              <Badge tone={s.kind === "direct" ? "outline" : "muted"}>{s.kind}</Badge>
              {label(s.type)} · {s.signal_date ? fmtDate(s.signal_date) : `found ${fmtDate(s.discovered_at)}`}
              {s.confidence != null && ` · conf ${s.confidence}`}
            </span>
          </div>
          <p className="mt-1 text-muted">{s.evidence}</p>
          <div className="mt-1 flex justify-between gap-2 text-xs">
            <span className="min-w-0 truncate"><Ext href={s.source_url} /></span>
            <span className="shrink-0 text-muted">{s.created_by}</span>
          </div>
        </div>
      ))}
    </div>
  );
}

/** Outreach is never sent by the system: a human approves, sends from their own mail client, then records it. */
export function OutreachCard({ o, update }: { o: Outreach; update: (s: State, fd: FormData) => Promise<State> }) {
  const mailto = o.contact_email
    ? `mailto:${o.contact_email}?subject=${encodeURIComponent(o.subject)}&body=${encodeURIComponent(o.body)}` : null;
  const next: Record<string, [string, string][]> = {
    draft: [["approved", "Approve"]],
    approved: [["sent", "Mark as sent"], ["draft", "Back to draft"]],
    sent: [["replied", "Mark replied"]],
    replied: [],
  };
  return (
    <div className="card space-y-3 p-4 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <Link href={`/companies/${o.company_id}?tab=outreach`} className="text-xs text-muted hover:text-accent">{o.company_name}</Link>
          <div className="font-medium">{o.subject}</div>
          <div className="text-xs text-muted">
            To: {o.contact_name ?? "no contact"}{o.contact_email && ` <${o.contact_email}>`} · {o.created_by} · {fmtDate(o.created_at)}
            {o.sent_at && ` · sent ${fmtDate(o.sent_at)}`}{o.follow_up_at && ` · follow up ${fmtDate(o.follow_up_at)}`}
          </div>
        </div>
        <StatusBadge s={o.status} />
      </div>
      {o.status === "draft" ? (
        <Form action={update} className="grid gap-2">
          <input name="subject" defaultValue={o.subject} aria-label="Subject" className="input" />
          <textarea name="body" defaultValue={o.body} rows={8} aria-label="Body" className="input font-mono text-xs" />
          <div className="flex flex-wrap items-center gap-2">
            <input name="follow_up_at" type="date" defaultValue={o.follow_up_at?.slice(0, 10)} aria-label="Follow-up date" className="input" />
            <button className="btn-ghost">Save edits</button>
            <button name="status" value="approved" className="btn">Approve</button>
          </div>
        </Form>
      ) : (
        <>
          <pre className="whitespace-pre-wrap rounded border border-border bg-background p-3 font-sans text-xs">{o.body}</pre>
          <Form action={update} className="flex flex-wrap items-center gap-2">
            {next[o.status].map(([v, l]) => <button key={v} name="status" value={v} className={v === "draft" ? "btn-ghost" : "btn"}>{l}</button>)}
            {o.status === "approved" && mailto && <a href={mailto} className="btn-ghost">Open in mail client</a>}
          </Form>
        </>
      )}
      {o.notes && <p className="text-xs text-muted">Notes: {o.notes}</p>}
    </div>
  );
}

export function SignalForm({ companyId, companies }: { companyId: number | null; companies?: { id: number; name: string }[] }) {
  return (
    <Form action={addSignal.bind(null, companyId)} className="mt-3 grid gap-2 sm:grid-cols-2">
      {companies && (
        <Field label="Company *" wide>
          <select name="company_id" required className="input">
            <option value="">Select…</option>
            {companies.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </Field>
      )}
      <Field label="Title *" wide><input name="title" required className="input" /></Field>
      <Field label="Kind">
        <select name="kind" className="input">
          <option value="direct">Direct — explicitly seeking the service</option>
          <option value="indirect">Indirect — business event implying need</option>
        </select>
      </Field>
      <Field label="Type *"><input name="type" required list="signal-types" placeholder="hiring_designer" className="input" /></Field>
      <datalist id="signal-types">{["hiring_designer", "hiring_uiux", "hiring_web_developer", "tender", "website_redesign_rfp", "rebrand", "expansion", "new_product", "fundraising", "digital_transformation", "new_reporting_requirement", "partnership"].map((t) => <option key={t} value={t} />)}</datalist>
      <Field label="Source URL *" wide><input name="source_url" type="url" required className="input" /></Field>
      <Field label="Evidence * (what the source actually says)" wide><textarea name="evidence" required rows={2} className="input" /></Field>
      <Field label="Source date"><input name="signal_date" type="date" className="input" /></Field>
      <Field label="Confidence 0–1"><input name="confidence" type="number" min={0} max={1} step={0.05} className="input" /></Field>
      <div><button className="btn">Save signal</button></div>
    </Form>
  );
}

export function PubCard({ p }: { p: Publication }) {
  return (
    <Link href={`/discovery/publications/${p.id}`} className="card group block overflow-hidden hover:border-accent">
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img src={fileURL(`/files/publications/${p.id}/pages/1`, 360)} alt={`Cover of ${p.title ?? "publication"}`} loading="lazy"
        className="aspect-[3/4] w-full border-b border-border bg-background object-cover object-top" />
      <div className="space-y-1 p-2.5 text-xs">
        <div className="line-clamp-2 font-medium text-foreground">{p.title}</div>
        <div className="flex items-center justify-between text-muted">
          <span>{p.year ?? "—"} · {p.page_count ?? "?"} pp</span>
          {p.design_score != null ? <span>design {p.design_score}</span> : <span>not analyzed</span>}
        </div>
      </div>
    </Link>
  );
}

export function OpportunityCard({ o, showCompany }: { o: Opportunity; showCompany?: boolean }) {
  const a = o.assessment;
  return (
    <div className={`card space-y-3 p-4 text-sm ${o.current === false ? "opacity-60" : ""}`}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          {showCompany && <Link href={`/companies/${o.company_id}?tab=opportunities`} className="font-medium hover:text-accent">{o.company_name}</Link>}
          <div className="font-medium capitalize">{label(o.service_category)}</div>
          <div className="text-xs text-muted">{o.created_by} · {fmtDate(o.created_at)} {o.current === false && "· superseded"}</div>
        </div>
        <div className="flex items-center gap-2"><Score v={o.score} /><PriorityBadge p={o.priority} /><StatusBadge s={o.review_status} /></div>
      </div>
      <p><span className="text-muted">Need:</span> {a.need}</p>
      <div className="grid gap-3 md:grid-cols-2">
        <div>
          <div className="text-xs font-medium uppercase tracking-wide text-muted">Observed facts</div>
          <ul className="list-disc pl-4">{a.facts.map((f, i) => <li key={i}>{f}</li>)}</ul>
        </div>
        {!!a.inferences?.length && (
          <div>
            <div className="text-xs font-medium uppercase tracking-wide text-muted">Inferences (not verified)</div>
            <ul className="list-disc pl-4 italic">{a.inferences.map((f, i) => <li key={i}>{f}</li>)}</ul>
          </div>
        )}
      </div>
      <div>
        <div className="text-xs font-medium uppercase tracking-wide text-muted">Evidence</div>
        <ul className="space-y-0.5 text-xs">{a.evidence.map((e, i) => <li key={i}><Ext href={e.source_url} /> {e.note && <span className="text-muted">— {e.note}</span>}</li>)}</ul>
      </div>
      <dl className="grid gap-x-4 gap-y-1 text-xs sm:grid-cols-2">
        {([["Recommended service", a.recommended_service], ["Decision-maker", a.decision_maker], ["Approach", a.approach],
          ["Timing", a.timing], ["Commercial potential", a.commercial_potential], ["Confidence", a.confidence],
          ["Risks", a.risks?.join("; ")]] as [string, string | undefined][]).filter(([, v]) => v).map(([k, v]) => (
          <div key={k}><dt className="inline text-muted">{k}: </dt><dd className="inline">{v}</dd></div>
        ))}
      </dl>
      <div className="flex flex-wrap gap-1 text-xs">{Object.entries(o.dimensions).map(([k, v]) => <Badge key={k}>{label(k)} {v}</Badge>)}</div>
      {o.review_status === "pending" && (
        <Form action={reviewOpportunity.bind(null, o.id)} className="flex gap-2">
          <button name="review_status" value="accepted" className="btn">Accept</button>
          <button name="review_status" value="rejected" className="btn-ghost">Reject</button>
        </Form>
      )}
    </div>
  );
}

export function ContactTable({ contacts, showCompany }: { contacts: Contact[]; showCompany?: boolean }) {
  return (
    <Table head={[...(showCompany ? ["Company"] : []), "Name", "Role", "Email", "LinkedIn", "Verified", "Source", "Added by"]}
      empty="No contacts. Only add publicly listed professional contacts with a source."
      rows={contacts.map((ct) => [
        ...(showCompany ? [<Link key="c" href={`/companies/${ct.company_id}?tab=contacts`} className="hover:text-accent">{ct.company_name}</Link>] : []),
        ct.name ?? "—", ct.role ?? "—", ct.email ? <a key="e" href={`mailto:${ct.email}`} className="text-accent">{ct.email}</a> : "—",
        ct.linkedin ? <Ext key="l" href={ct.linkedin}>profile</Ext> : "—",
        ct.verified ? <Badge key="v" tone="ok">yes</Badge> : <Badge key="v">no</Badge>,
        <Ext key="s" href={ct.source_url}>source</Ext>, <span key="b" className="text-xs text-muted">{ct.created_by}</span>,
      ])} />
  );
}
