import { get, qs, type Contact } from "@/lib/api";
import { ContactTable } from "@/components/records";
import { one, PageHeader } from "@/components/ui";

export default async function Contacts({ searchParams }: PageProps<"/contacts">) {
  const q = one((await searchParams).q);
  const contacts = await get<Contact[]>(`/contacts?${qs({ q })}`);
  return (
    <div className="space-y-5">
      <PageHeader title="Contacts" sub="Publicly listed professional contacts only, each with its source. Add them from a company page." />
      <form className="flex gap-2">
        <input name="q" defaultValue={q} placeholder="Search name, role, company" aria-label="Search" className="input min-w-0 flex-1" />
        <button className="btn">Search</button>
      </form>
      <ContactTable contacts={contacts} showCompany />
    </div>
  );
}
