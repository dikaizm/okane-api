import { createHmac, timingSafeEqual } from "node:crypto";

export const SESSION_COOKIE = "okane_session";

function secret() {
  const s = process.env.SESSION_SECRET;
  if (!s || s.length < 32) throw new Error("SESSION_SECRET must be set (>= 32 chars) in .env.local");
  return s;
}

const mac = (v: string) => createHmac("sha256", secret()).update(v).digest();

/** Stateless session: "<expiry ms>.<hmac>". */
export function createSession(days = 7) {
  const exp = String(Date.now() + days * 864e5);
  return { value: `${exp}.${mac(exp).toString("hex")}`, expires: new Date(Number(exp)) };
}

export function verifySession(v?: string) {
  const [exp, sig] = v?.split(".") ?? [];
  if (!exp || !sig || Number(exp) < Date.now()) return false;
  const got = Buffer.from(sig, "hex");
  const want = mac(exp);
  return got.length === want.length && timingSafeEqual(got, want);
}
