"use client";

import { useActionState, type ReactNode } from "react";
import type { State } from "@/app/actions";

/** Form bound to a server action; shows the action's error/ok message inline. */
export function Form({
  action, children, className,
}: { action: (s: State, fd: FormData) => Promise<State>; children: ReactNode; className?: string }) {
  const [state, formAction, pending] = useActionState(action, null);
  return (
    <form action={formAction} className={className} aria-busy={pending}>
      {children}
      {state?.error && <p role="alert" className="col-span-full text-sm text-red-700 dark:text-red-400">{state.error}</p>}
      {state?.ok && <p role="status" className="col-span-full text-sm text-emerald-700 dark:text-emerald-400">{state.ok}</p>}
    </form>
  );
}

export function Submit({ children, name, value, variant = "primary" }: {
  children: ReactNode; name?: string; value?: string; variant?: "primary" | "ghost";
}) {
  return (
    <button name={name} value={value} className={variant === "primary" ? "btn" : "btn-ghost"}>
      {children}
    </button>
  );
}
