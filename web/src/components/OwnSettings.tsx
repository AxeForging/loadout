import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type OwnSettings as Own } from "../api";
import { LoadError } from "./LoadError";
import { SettingPicker } from "./SettingPicker";

// Settings your agents have now, to put into the store by name. The agent's
// own file is only read.
export function OwnSettings() {
  const own = useQuery({ queryKey: ["own-settings"], queryFn: api.ownSettings });
  if (own.isLoading) return <p className="text-xs text-ink-faint">Looking at your agents…</p>;
  if (own.isError)
    return <LoadError what="your agents' settings" error={own.error} onRetry={() => void own.refetch()} />;
  const agents = own.data ?? [];
  return (
    <div className="space-y-4">
      <p className="text-xs leading-relaxed text-ink-dim">
        Tick what you want to share. Nothing is ticked for you, and your agent's own file stays as it is.
      </p>
      {agents.length === 0 ? <p className="text-xs text-ink-dim">No agent is installed on this machine.</p> : null}
      {agents.map((a) => (
        // A file that changed is another list: ticks for the old one don't carry over.
        <AgentSettings key={`${a.agent}-${a.sum}`} own={a} />
      ))}
    </div>
  );
}

function AgentSettings({ own }: { own: Own }) {
  const queryClient = useQueryClient();
  const [item, setItem] = useState("my-settings");
  const put = useMutation({
    mutationFn: (what: { item: string; settings: string[]; replace: boolean }) =>
      api.ownSettingsAdopt({ agent: own.agent, sum: own.sum, ...what }),
    onSuccess: () => void queryClient.invalidateQueries(),
  });
  if (own.problem)
    return <p className="break-words font-mono text-xs text-ink-dim">{own.problem}</p>;
  if (own.settings.length === 0) return <p className="font-mono text-xs text-ink-dim">{own.agent} sets nothing.</p>;
  const inStore = own.settings.filter((s) => s.taken).map((s) => s.name);
  return (
    <div>
      <p className="mb-1.5 break-all font-mono text-xs text-ink-faint">{own.file}</p>
      <SettingPicker
        label={`Settings of ${own.agent}`}
        settings={own.settings.map((s) => ({ ...s, taken: false }))}
        busy={put.isPending || item.trim() === ""}
        action={(n) => (put.isPending ? "Putting them in…" : `Put ${n} into the store`)}
        onPick={(settings) => put.mutate({ item: item.trim(), settings, replace: false })}
      >
        <label className="flex flex-col gap-1 text-xs text-ink-dim">
          Item they go into
          <input type="text" value={item} onChange={(e) => setItem(e.target.value)} className="field w-48" />
        </label>
      </SettingPicker>
      {inStore.length > 0 ? (
        <p className="mt-1.5 text-xs text-ink-dim">
          In your store already: <span className="break-words font-mono">{inStore.join(", ")}</span>
        </p>
      ) : null}
      {put.isError ? (
        <p role="alert" className="mt-2 break-words text-xs text-danger">{put.error.message}</p>
      ) : null}
      {put.isSuccess && put.data.replaces.length > 0 ? (
        <div role="status" className="mt-2 space-y-2 text-xs text-ink-dim">
          <p>
            Nothing written yet: <span className="font-mono text-ink">{put.data.item}</span> has other values now.
          </p>
          <ul className="space-y-1 break-words font-mono">
            {put.data.replaces.map((s) => (
              <li key={s.name}>
                {s.name}: {s.value}
              </li>
            ))}
          </ul>
          <button
            type="button"
            onClick={() => put.variables && put.mutate({ ...put.variables, replace: true })}
            className="btn-ghost !py-1 text-xs"
          >
            Replace {put.data.replaces.length === 1 ? "it" : "them"}
          </button>
        </div>
      ) : put.isSuccess ? (
        <p role="status" className="mt-2 text-xs text-sync">
          ■ {put.data.settings.length} in <span className="font-mono">{put.data.item}</span>. Whoever gets your store can
          read them.
        </p>
      ) : null}
    </div>
  );
}
