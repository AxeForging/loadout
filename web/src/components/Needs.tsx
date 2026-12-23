import type { Need } from "../api";

/** The variables an MCP server is filled from, and what is still to do here. */
export function Needs({ needs }: { needs: Need[] }) {
  const missing = needs.filter((n) => !n.set).map((n) => n.name);
  const there = needs.filter((n) => n.set).map((n) => n.name);
  return (
    <>
      {there.length > 0 ? <span className="block text-ink-dim">needs {there.join(", ")}: set on this machine</span> : null}
      {missing.length > 0 ? (
        <span className="block text-warn">
          needs {missing.join(", ")}: not set here. Set it where your agent starts, never in the store
        </span>
      ) : null}
    </>
  );
}
