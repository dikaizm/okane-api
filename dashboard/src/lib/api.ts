import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { createHmac } from "node:crypto";
import { SESSION_COOKIE, verifySession } from "./session";

const BASE = process.env.API_URL ?? "http://localhost:8090";
export const API = BASE + "/api";

export const STATUSES = [
  "discovered", "researching", "qualified", "ready", "contacted",
  "replied", "meeting", "proposal", "won", "lost",
] as const;
export type Status = (typeof STATUSES)[number];
export type Priority = "high" | "medium" | "low";

export type Company = {
  id: number; name: string; domain: string | null; website: string | null; industry: string | null;
  country: string | null; city: string | null; description: string | null; size_class: string | null;
  status: Status; created_at: string; updated_at: string; score: number | null; priority: Priority | null;
  category: string | null; latest_signal: string | null; sources: string[];
};

export type Signal = {
  id: number; company_id: number; company_name?: string; kind: "direct" | "indirect"; type: string; title: string;
  evidence: string; source_url: string; signal_date: string | null; confidence: number | null; discovered_at: string;
  created_by: string | null;
};

export type Fact = {
  id: number; key: string; value: string; verified: boolean; confidence: number | null; source_url: string; collected_at: string;
};

export type Publication = {
  id: number; company_id: number | null; company_name: string | null; url: string; title: string | null;
  category: string | null; year: number | null; page_count: number | null; status: string; error: string | null;
  duplicate_of: number | null; source_query: string | null; search_title: string | null; snippet: string | null;
  size_bytes: number | null; meta: Record<string, string>; discovered_at: string; processed_at: string | null;
  design_score: number | null; analyzed_at: string | null;
};

export type PageFinding = { page?: number; issue?: string; evidence?: string; severity?: string };
export type PublicationAnalysis = {
  id: number; overall_score: number | null; scores: Record<string, number>; page_findings: PageFinding[];
  model: string | null; created_at: string; created_by: string | null;
};

export type Website = {
  id: number; company_id: number | null; company_name: string | null; url: string;
  tech: { detected?: string[]; server?: string }; status: string; error: string | null; last_audit_at: string | null;
  created_at: string; overall_score: number | null; scores: Record<string, number> | null; analysis_source: string | null;
};

export type WebsiteAnalysis = {
  id: number; website_id: number; source: string; overall_score: number | null; scores: Record<string, number>;
  measured: Record<string, unknown>; ai_findings: { area?: string; issue?: string; evidence?: string; recommendation?: string }[];
  screenshots: string[]; model: string | null; created_at: string; created_by: string | null;
};

export type Assessment = {
  need: string; recommended_service?: string; facts: string[]; inferences?: string[] | null;
  evidence: { source_url: string; note?: string }[]; decision_maker?: string; approach?: string; risks?: string[] | null;
  commercial_potential?: string; timing?: string; confidence?: string;
};

export type Opportunity = {
  id: number; company_id: number; company_name: string; service_category: string; score: number; priority: Priority;
  dimensions: Record<string, number>; assessment: Assessment; review_status: "pending" | "accepted" | "rejected";
  created_by: string | null; created_at: string; current?: boolean;
};

export type Contact = {
  id: number; company_id: number; company_name?: string; name: string | null; role: string | null; email: string | null;
  linkedin: string | null; verified: boolean; source_url: string; created_at: string; created_by: string | null;
};

export type Outreach = {
  id: number; company_id: number; company_name: string; contact_id: number | null; contact_name: string | null;
  contact_email: string | null; contact_role: string | null; subject: string; body: string;
  status: "draft" | "approved" | "sent" | "replied"; sent_at: string | null; follow_up_at: string | null;
  notes: string | null; created_at: string; updated_at: string; created_by: string | null;
};

export type Run = {
  id: number; kind: string; trigger: string; params: Record<string, unknown>; queries: number; found: number;
  inserted: number; error: string | null; started_at: string; finished_at: string | null;
};

export type DiscoveryConfig = {
  enabled: boolean; frequency_hours: number; categories: string[]; languages: string[]; years: number[];
  keywords: string[] | null; max_queries: number; results_per_query: number;
};

export type Config = {
  weights: Record<string, number>;
  priority: { high: number; medium: number };
  discovery: DiscoveryConfig;
  websites: { reaudit_days: number };
  targets: { industries: string[] | null; countries: string[] | null; company_sizes: string[] | null; services: string[] | null };
  min_lead_score: number;
};

export type Settings = {
  config: Config; dimensions: string[]; service_categories: string[]; publication_categories: string[];
  brave_configured: boolean;
};

export type Point = { label: string; value: number };
export type Stats = {
  companies: number; publications: number; publications_analyzed: number; websites: number; new_signals_7d: number;
  high_priority: number; pending_review: number; drafts: number; pipeline: Partial<Record<Status, number>>;
  by_industry: Point[]; by_country: Point[]; by_category: Point[]; score_histogram: Point[];
  discovery_trend: { label: string; companies: number; publications: number; signals: number }[];
};

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

/** Every backend call is gated by the dashboard session, so pages and server actions are both protected. */
export async function requireSession() {
  await connection(); // request-time only: session expiry reads the clock
  if (!verifySession((await cookies()).get(SESSION_COOKIE)?.value)) redirect("/login");
}

export const apiHeaders = () => ({ Authorization: `Bearer ${process.env.API_TOKEN}`, "X-Actor": "dashboard" });

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  await requireSession();
  const res = await fetch(API + path, {
    ...init,
    headers: { ...apiHeaders(), ...(init?.body ? { "Content-Type": "application/json" } : {}) },
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, body.error ?? res.statusText);
  return body as T;
}

export const get = <T,>(path: string) => call<T>(path);
export const send = <T,>(path: string, method: string, body: unknown) =>
  call<T>(path, { method, body: JSON.stringify(body) });

/** Query string from non-empty values. */
export const qs = (o: Record<string, string | undefined>) =>
  new URLSearchParams(Object.entries(o).filter((e): e is [string, string] => !!e[1])).toString();

/** FormData → JSON, dropping empty fields so optional columns stay NULL. */
export const formJSON = (fd: FormData) =>
  Object.fromEntries([...fd].filter(([k, v]) => v !== "" && !k.startsWith("$")));

/** Checks the owner password on the API (shared lockout with OAuth consent). Not session-gated: it is the login. */
export async function verifyOwnerPassword(password: string): Promise<{ ok: boolean; error?: string }> {
  const res = await fetch(API + "/owner/verify", {
    method: "POST", headers: { ...apiHeaders(), "Content-Type": "application/json" }, body: JSON.stringify({ password }),
  });
  if (res.ok) return { ok: true };
  return { ok: false, error: (await res.json().catch(() => ({}))).error ?? "Login failed" };
}

/** Browser-facing signed URL for a stored PDF or page render, valid until the next 6-hour boundary (+6h). */
export function fileURL(path: string, w?: number) {
  const exp = Math.ceil(Date.now() / 1000 / 21600) * 21600 + 21600; // stable within a window → browser-cacheable
  const sig = createHmac("sha256", process.env.API_TOKEN ?? "").update(`${path}|${exp}`).digest("hex");
  return `${BASE}${path}?exp=${exp}&sig=${sig}${w ? `&w=${w}` : ""}`;
}
