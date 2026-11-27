import { Explorer } from "../explorer";

export default async function Prospects({ searchParams }: PageProps<"/prospects">) {
  return (
    <Explorer
      title="Prospects"
      sub="Companies with a live opportunity or already in the pipeline, ranked by lead score."
      prospects
      searchParams={await searchParams}
    />
  );
}
