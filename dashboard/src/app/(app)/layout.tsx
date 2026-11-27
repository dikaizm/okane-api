import { Suspense } from "react";
import { logout } from "@/app/actions";
import { Nav, NavLinks } from "./nav";

export default function AppLayout({ children }: LayoutProps<"/">) {
  return (
    <div className="flex min-h-screen flex-col md:flex-row">
      <aside className="border-b border-border bg-card p-3 md:sticky md:top-0 md:flex md:h-screen md:w-60 md:shrink-0 md:flex-col md:border-r md:border-b-0">
        <div className="mb-3 px-2.5 text-sm font-semibold tracking-tight">Okane Factory</div>
        <Suspense fallback={<NavLinks path="" />}>
          <Nav />
        </Suspense>
        <form action={logout} className="mt-auto hidden pt-4 md:block">
          <button className="px-2.5 text-xs text-muted hover:text-foreground">Sign out</button>
        </form>
      </aside>
      <main className="min-w-0 flex-1 p-4 md:p-8">{children}</main>
    </div>
  );
}
