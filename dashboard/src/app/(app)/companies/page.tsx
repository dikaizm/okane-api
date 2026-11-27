import { Explorer } from "../explorer";

export default async function Companies({ searchParams }: PageProps<"/companies">) {
  return (
    <Explorer
      title="Companies"
      sub="Every discovered company, deduplicated by domain."
      prospects={false}
      searchParams={await searchParams}
    />
  );
}
