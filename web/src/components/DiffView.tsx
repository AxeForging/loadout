// One rendering for unified diffs everywhere (matrix, store, review bar).
// A bare red/green diff reads as "red = will be deleted", which is exactly
// wrong for a file loadout is going to KEEP — so every diff carries a
// legend saying what each side is, and the two file-header lines (the same
// long absolute path twice) are dropped in favour of it.
export type DiffLegend = { minus: string; plus: string };

export const defaultLegend: DiffLegend = {
  minus: "installed now",
  plus: "your store's version",
};

const isFileHeader = (line: string) => line.startsWith("--- ") || line.startsWith("+++ ");

export function DiffView({ diff, legend = defaultLegend }: { diff: string; legend?: DiffLegend }) {
  const lines = diff.split("\n").filter((l) => !isFileHeader(l));
  return (
    <figure className="overflow-hidden rounded-lg border border-line bg-bg-deep/60">
      <figcaption className="flex flex-wrap gap-x-5 gap-y-1 border-b border-line px-4 py-2 font-mono text-xs">
        <span className="text-danger">− {legend.minus}</span>
        <span className="text-sync">+ {legend.plus}</span>
      </figcaption>
      <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed">
        {lines.map((line, i) => (
          <span
            key={i}
            className={
              line.startsWith("+")
                ? "block text-sync"
                : line.startsWith("-")
                  ? "block text-danger"
                  : "block text-ink-faint"
            }
          >
            {line || " "}
          </span>
        ))}
      </pre>
    </figure>
  );
}
