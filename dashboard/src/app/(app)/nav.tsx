"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";

const NAV: { label: string; href?: string; children?: { label: string; href: string }[] }[] = [
  { label: "Overview", href: "/" },
  {
    label: "Discovery",
    children: [
      { label: "Publication Intelligence", href: "/discovery/publications" },
      { label: "Website Intelligence", href: "/discovery/websites" },
      { label: "Demand Intelligence", href: "/discovery/demand" },
    ],
  },
  { label: "Prospects", href: "/prospects" },
  { label: "Companies", href: "/companies" },
  { label: "Opportunities", href: "/opportunities" },
  { label: "Contacts", href: "/contacts" },
  { label: "Outreach", href: "/outreach" },
  { label: "Automation", href: "/automation" },
  { label: "Settings", href: "/settings" },
];

export const Nav = () => <NavLinks path={usePathname()} />;

/** Pure nav; rendered with path="" as the static Suspense fallback. */
export function NavLinks({ path }: { path: string }) {
  const item = (label: string, href: string, indent = false) => {
    const active = href === "/" ? path === "/" : path.startsWith(href);
    return (
      <Link
        key={href}
        href={href}
        className={`block shrink-0 rounded-md px-2.5 py-1.5 text-sm ${indent ? "md:pl-5" : ""} ${
          active ? "bg-accent/10 font-medium text-accent" : "text-muted hover:text-foreground"
        }`}
      >
        {label}
      </Link>
    );
  };
  return (
    <nav className="flex gap-1 overflow-x-auto md:flex-col md:overflow-visible">
      {NAV.map((n) =>
        n.children ? (
          <div key={n.label} className="contents md:block">
            <div className="hidden px-2.5 pt-3 pb-1 text-xs font-medium uppercase tracking-wide text-muted md:block">
              {n.label}
            </div>
            {n.children.map((c) => item(c.label, c.href, true))}
          </div>
        ) : (
          item(n.label, n.href!)
        ),
      )}
    </nav>
  );
}
