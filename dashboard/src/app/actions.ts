"use server";

import { revalidatePath } from "next/cache";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { ApiError, formJSON, get, send, verifyOwnerPassword, type Company, type Config, type Settings } from "@/lib/api";
import { createSession, SESSION_COOKIE } from "@/lib/session";

export type State = { error?: string; ok?: string } | null;

/** Runs an API mutation; API validation errors become form state instead of an error page. */
async function attempt(fn: () => Promise<unknown>, ok = "Saved"): Promise<State> {
  try {
    await fn();
  } catch (e) {
    if (e instanceof ApiError) return { error: e.message };
    throw e; // redirects and real failures
  }
  revalidatePath("/", "layout");
  return { ok };
}

const lines = (v: FormDataEntryValue | null) =>
  String(v ?? "").split("\n").map((s) => s.trim()).filter(Boolean);
const list = (v: FormDataEntryValue | null) =>
  String(v ?? "").split(",").map((s) => s.trim()).filter(Boolean);
const num = (v: FormDataEntryValue | null) => (v === null || v === "" ? undefined : Number(v));

// ---- auth ----

export async function login(_: State, fd: FormData): Promise<State> {
  const r = await verifyOwnerPassword(String(fd.get("password") ?? ""));
  if (!r.ok) return { error: r.error };
  const s = createSession();
  (await cookies()).set(SESSION_COOKIE, s.value, {
    httpOnly: true, sameSite: "lax", secure: process.env.NODE_ENV === "production", expires: s.expires, path: "/",
  });
  redirect("/");
}

export async function logout() {
  (await cookies()).delete(SESSION_COOKIE);
  redirect("/login");
}

// ---- companies ----

export async function createCompany(_: State, fd: FormData): Promise<State> {
  let r: { company: Company; duplicate: boolean } | undefined;
  const s = await attempt(async () => (r = await send("/companies", "POST", formJSON(fd))));
  if (s?.error || !r) return s;
  redirect(`/companies/${r.company.id}${r.duplicate ? "?duplicate=1" : ""}`);
}

export async function updateCompany(id: number, _: State, fd: FormData) {
  return attempt(() => send(`/companies/${id}`, "PATCH", Object.fromEntries(fd)));
}

export async function addFact(id: number, _: State, fd: FormData) {
  return attempt(() => send(`/companies/${id}/facts`, "POST", {
    ...formJSON(fd), verified: fd.get("verified") === "on", confidence: num(fd.get("confidence")),
  }));
}

export async function addSignal(companyId: number | null, _: State, fd: FormData) {
  return attempt(() => send("/signals", "POST", {
    ...formJSON(fd), company_id: companyId ?? num(fd.get("company_id")), confidence: num(fd.get("confidence")),
  }));
}

// ---- publications ----

export async function addPublication(_: State, fd: FormData) {
  return attempt(() => send("/publications", "POST", {
    ...formJSON(fd), company_id: num(fd.get("company_id")), year: num(fd.get("year")),
  }), "Queued — the worker downloads and analyzes it within seconds");
}

export async function correctPublication(id: number, _: State, fd: FormData) {
  return attempt(() => send(`/publications/${id}`, "PATCH", {
    ...formJSON(fd), company_id: num(fd.get("company_id")), year: num(fd.get("year")),
  }));
}

export async function runDiscovery(_: State, fd: FormData) {
  void fd;
  return attempt(() => send("/discovery/publications", "POST", {}), "Discovery run started — see runs below");
}

// ---- websites ----

export async function addWebsite(companyId: number | null, _: State, fd: FormData) {
  return attempt(() => send("/websites", "POST", {
    ...formJSON(fd), company_id: companyId ?? num(fd.get("company_id")),
  }), "Queued for audit");
}

export async function reaudit(id: number, _: State, fd: FormData) {
  void fd;
  return attempt(() => send(`/websites/${id}/audit`, "POST", {}), "Re-audit queued");
}

// ---- opportunities ----

export async function addOpportunity(companyId: number, _: State, fd: FormData) {
  const s = await get<Settings>("/settings");
  const dimensions = Object.fromEntries(s.dimensions.map((d) => [d, Number(fd.get(`dim_${d}`) ?? 0)]));
  return attempt(() => send("/opportunities", "POST", {
    company_id: companyId,
    service_category: fd.get("service_category"),
    dimensions,
    assessment: {
      need: fd.get("need"),
      recommended_service: fd.get("recommended_service") || undefined,
      facts: lines(fd.get("facts")),
      inferences: lines(fd.get("inferences")),
      evidence: lines(fd.get("evidence")).map((l) => {
        const [source_url, ...note] = l.split("|");
        return { source_url: source_url.trim(), note: note.join("|").trim() };
      }),
      decision_maker: fd.get("decision_maker") || undefined,
      approach: fd.get("approach") || undefined,
      risks: lines(fd.get("risks")),
      confidence: fd.get("confidence") || undefined,
    },
  }));
}

export async function reviewOpportunity(id: number, _: State, fd: FormData) {
  return attempt(() => send(`/opportunities/${id}`, "PATCH", { review_status: fd.get("review_status") }), "Review saved");
}

// ---- contacts & outreach ----

export async function addContact(companyId: number, _: State, fd: FormData) {
  return attempt(() => send("/contacts", "POST", { ...formJSON(fd), company_id: companyId, verified: fd.get("verified") === "on" }));
}

export async function draftOutreach(companyId: number, _: State, fd: FormData) {
  return attempt(() => send("/outreach", "POST", { ...formJSON(fd), company_id: companyId, contact_id: num(fd.get("contact_id")) }), "Draft saved");
}

export async function updateOutreach(id: number, _: State, fd: FormData) {
  return attempt(() => send(`/outreach/${id}`, "PATCH", formJSON(fd)));
}

// ---- settings ----

async function saveConfig(mutate: (c: Config) => void, ok: string) {
  return attempt(async () => {
    const { config } = await get<Settings>("/settings");
    mutate(config);
    const r = await send<{ rescored: number }>("/settings", "PUT", config);
    ok = ok.replace("{n}", String(r.rescored));
  }).then((s) => (s?.ok ? { ok } : s));
}

export async function saveScoring(_: State, fd: FormData) {
  return saveConfig((c) => {
    for (const k of Object.keys(c.weights)) c.weights[k] = Number(fd.get(`w_${k}`) ?? c.weights[k]);
    c.priority = { high: Number(fd.get("high")), medium: Number(fd.get("medium")) };
    c.min_lead_score = Number(fd.get("min_lead_score") ?? 0);
    c.targets = {
      industries: list(fd.get("industries")), countries: list(fd.get("countries")),
      company_sizes: list(fd.get("company_sizes")), services: fd.getAll("services").map(String),
    };
  }, "Saved — {n} opportunities re-scored");
}

export async function saveAutomation(_: State, fd: FormData) {
  return saveConfig((c) => {
    c.discovery = {
      enabled: fd.get("enabled") === "on",
      frequency_hours: Number(fd.get("frequency_hours")),
      categories: fd.getAll("categories").map(String),
      languages: fd.getAll("languages").map(String),
      years: list(fd.get("years")).map(Number).filter(Boolean),
      keywords: list(fd.get("keywords")),
      max_queries: Number(fd.get("max_queries")),
      results_per_query: Number(fd.get("results_per_query")),
    };
    c.websites = { reaudit_days: Number(fd.get("reaudit_days")) };
  }, "Automation saved");
}

export async function revokeClient(id: string, _: State, fd: FormData) {
  void fd;
  return attempt(() => send(`/oauth/clients/${encodeURIComponent(id)}`, "DELETE", {}), "Revoked");
}
