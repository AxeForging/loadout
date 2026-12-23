import { useQuery } from "@tanstack/react-query";
import { api } from "../api";

/** The full text of instructions that were just taken: they steer your agents. */
export function TakenTexts({ ids }: { ids: string[] }) {
  return ids.map((id) => <TakenText key={id} id={id} />);
}

function TakenText({ id }: { id: string }) {
  const item = useQuery({ queryKey: ["artifact", id], queryFn: () => api.artifact(id) });
  return (
    <section aria-label={`What ${id} says`} className="rounded-lg border border-line p-3">
      <h3 className="text-sm font-medium text-ink">
        <span className="font-mono">{id}</span> will tell your agents
      </h3>
      <pre tabIndex={0} className="mt-2 max-h-72 overflow-auto whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-ink-dim">
        {item.isError ? `Could not read it: ${item.error.message}` : Object.values(item.data?.files ?? {}).join("\n")}
      </pre>
    </section>
  );
}
