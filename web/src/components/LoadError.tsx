import { isSignedOut } from "./SignedIn";

// A failed load is its own state — never the empty state. Two cases read
// differently: the server is gone (fetch itself failed) vs. the server
// answered with a problem (its message is the useful part).
const unreachable = /failed to fetch|networkerror|load failed|network request failed/i;

export function LoadError({
  what,
  error,
  onRetry,
}: {
  what: string;
  error: unknown;
  onRetry?: () => void;
}) {
  const message = error instanceof Error ? error.message : String(error);
  const gone = unreachable.test(message);
  const signedOut = isSignedOut(error);
  return (
    <div role="alert" className="max-w-[65ch] rounded-lg border border-danger/50 bg-danger-dim/30 p-5">
      <p className="text-sm font-medium text-ink">
        <span aria-hidden className="mr-2 font-mono text-xs text-danger">
          ✕
        </span>
        {gone ? `loadout is not answering — ${what} could not be loaded.` : `Could not load ${what}.`}
      </p>
      {gone ? (
        <p className="mt-2 text-sm leading-relaxed text-ink-dim">
          This page talks to <code className="font-mono text-xs text-ink">loadout serve</code> on your
          machine. Check that it is still running in your terminal, then try again. Nothing was
          changed.
        </p>
      ) : (
        <>
          <p className="mt-2 break-words font-mono text-xs leading-relaxed text-danger">{message}</p>
          {signedOut ? null : (
            <p className="mt-2 text-sm leading-relaxed text-ink-dim">
              Something in the store is broken. Run{" "}
              <code className="font-mono text-xs text-ink">loadout doctor</code> in a terminal to see
              which item and why. Nothing was changed.
            </p>
          )}
        </>
      )}
      {onRetry ? (
        <button type="button" onClick={onRetry} className="btn-ghost mt-4">
          Try again
        </button>
      ) : null}
    </div>
  );
}
