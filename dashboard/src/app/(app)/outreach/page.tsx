import Link from "next/link";
import { get, qs, type Outreach } from "@/lib/api";
import { OutreachCard } from "@/components/records";
import { one, PageHeader } from "@/components/ui";
import { updateOutreach } from "@/app/actions";

const VIEWS: [string, string][] = [["", "All"], ["draft", "Drafts"], ["approved", "Approved"], ["sent", "Sent"], ["replied", "Replied"]];

export default async function OutreachPage({ searchParams }: PageProps<"/outreach">) {
  const sp = await searchParams;
  const status = one(sp.status), due = one(sp.due);
  const items = await get<Outreach[]>(`/outreach?${qs({ status, due })}`);
  return (
    <div className="space-y-5">
      <PageHeader title="Outreach"
        sub="Agents draft, you approve. Nothing is sent automatically: send from your mail client, then mark it sent." />
      <nav className="flex flex-wrap gap-1 text-sm">
        {VIEWS.map(([v, l]) => (
          <Link key={l} href={v ? `?status=${v}` : "?"} className={`rounded-md px-2.5 py-1 ${status === v && !due ? "bg-accent/10 text-accent" : "text-muted hover:text-foreground"}`}>{l}</Link>
        ))}
        <Link href="?due=1" className={`rounded-md px-2.5 py-1 ${due ? "bg-accent/10 text-accent" : "text-muted hover:text-foreground"}`}>Follow-ups due</Link>
      </nav>
      <div className="space-y-3">
        {items.map((o) => <OutreachCard key={o.id} o={o} update={updateOutreach.bind(null, o.id)} />)}
        {!items.length && <div className="card p-6 text-sm text-muted">Nothing here.</div>}
      </div>
    </div>
  );
}
