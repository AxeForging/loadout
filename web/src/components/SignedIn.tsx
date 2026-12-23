import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../api";
import { key } from "../session";

export const isSignedOut = (error: unknown) =>
  error instanceof Error && error.message.startsWith("not signed in");

/**
 * Shows the UI to a browser that has the key, and what to do to any other. A
 * page that already shows something stays when the server is started again, so
 * nothing typed is lost: opening the new address in another tab is enough.
 */
export function SignedIn({ children }: { children: ReactNode }) {
  const known = key() !== "";
  const overview = useQuery({ queryKey: ["overview"], queryFn: api.overview, enabled: known });
  if (!known || (!overview.data && isSignedOut(overview.error))) return <Locked />;
  if (overview.isPending) return null;
  return children;
}

function Locked() {
  return (
    <main className="mx-auto max-w-[36rem] px-6 py-[15vh] leading-relaxed text-ink-dim">
      <h1 className="text-2xl font-semibold text-ink">Open the address from your terminal</h1>
      <p className="mt-4">
        loadout is running, but this browser isn't signed in to it. That is normal for a bookmark, or after{" "}
        <code className="font-mono text-ink">loadout serve</code> was started again: the address is new every
        time.
      </p>
      <p className="mt-4">
        Look in the terminal where <code className="font-mono text-ink">loadout serve</code> runs, and open the
        whole address after <code className="font-mono text-ink">loadout web UI:</code>, up to its last letter.
      </p>
    </main>
  );
}
