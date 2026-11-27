"use client";

export default function Error({ error, reset }: { error: Error & { digest?: string }; reset: () => void }) {
  return (
    <div className="card max-w-xl space-y-2 p-5">
      <h1 className="font-semibold">Something went wrong</h1>
      <p className="text-sm text-muted">
        Usually the API is not running or not reachable at <code>API_URL</code>. {error.digest && <>Ref: {error.digest}</>}
      </p>
      <button onClick={reset} className="btn">Retry</button>
    </div>
  );
}
