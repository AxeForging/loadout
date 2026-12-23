import type { RunFile } from "../api";

/** What the files that get run say, in full, or where to read a long one. */
export function RunFiles({ files = [] }: { files?: RunFile[] }) {
  return files.map((f) =>
    f.text ? (
      <span key={f.name} role="group" aria-label={`What ${f.name} runs`} className="mt-1 block">
        <span className="text-ink-dim">
          {f.name} ({f.lines} {f.lines === 1 ? "line" : "lines"}
          {f.masked ? "; *** looks like a token" : ""}):
        </span>
        <span tabIndex={0} className="mt-1 block max-h-72 overflow-auto whitespace-pre-wrap break-words rounded border border-line p-2 text-ink">
          {f.text}
        </span>
      </span>
    ) : (
      <span key={f.name} className="mt-1 block text-warn">
        {f.bytes === 0
          ? `${f.name} is empty`
          : `${f.name}: ${f.binary ? "not text, so nobody can read what it does" : `too long to show here (${f.lines} lines)`}, ${f.bytes} bytes. Look at it first: ${f.path ?? "in the repo"}`}
      </span>
    ),
  );
}
