import { useRef } from "react";
import type { Change, Clash } from "../api";

type Row = {
  key: string;
  agent: string;
  setting: string;
  why: string;
  options: { use: string; label: string; value: string }[];
};

const useOf = (setting: string, item: string) => `${setting}=${item}`;
/** The setting a "setting=item" answer is about. */
const settingOf = (use: string) => use.slice(0, use.lastIndexOf("="));

/** The answers with one more, instead of an earlier one about the same setting. */
export function answer(uses: string[], setting: string, use: string) {
  const others = uses.filter((u) => settingOf(u) !== setting);
  return use ? [...others, use] : others;
}

// A setting has one value. Where several are wanted, the person picks: between
// items of the store that disagree, and between their own value and an item's.
export function SettingChoices({
  clashes,
  kept,
  uses,
  busy,
  onChange,
}: {
  clashes: Clash[];
  kept: Change[];
  uses: string[];
  busy: boolean;
  onChange: (uses: string[]) => void;
}) {
  // The rows about the person's own values, as first shown: once a value is
  // taken it isn't "kept" any more, and the row stays so the pick can be undone.
  const own = useRef(new Map<string, Row>());
  const asked = (setting: string) => uses.some((u) => settingOf(u) === setting);
  const rows: Row[] = clashes
    .filter((c) => !c.chosen || c.changed || asked(c.setting))
    .map((c) => ({
      key: `${c.agent}|${c.setting}`,
      agent: c.agent,
      setting: c.setting,
      why: c.gone
        ? `You chose ${c.gone}, and it doesn't set this any more.`
        : c.changed
          ? `${c.chosen}, which you chose for this, has a new value.`
          : "Items in your store disagree.",
      options: c.options.map((o) => ({
        use: useOf(c.setting, o.item),
        label: o.source ? `${o.item}, from ${o.source}` : `${o.item}, your own item`,
        value: o.value,
      })),
    }));
  for (const c of kept) {
    for (const s of c.settings ?? []) {
      if (s.list || clashes.some((x) => x.agent === c.agent && x.setting === s.key)) continue;
      own.current.set(`${c.agent}|${s.key}`, {
        key: `${c.agent}|${s.key}`,
        agent: c.agent,
        setting: s.key,
        why: "You have another value in your file.",
        options: [
          { use: "", label: "keep mine", value: s.from === "yours" ? "" : s.from || "not set" },
          { use: useOf(s.key, c.artifact), label: `take it from ${c.artifact}`, value: s.to },
        ],
      });
    }
  }
  const isKept = (r: Row) =>
    kept.some((c) => c.agent === r.agent && (c.settings ?? []).some((x) => x.key === r.setting));
  for (const r of own.current.values()) {
    if (isKept(r) || asked(r.setting)) rows.push(r);
  }
  if (rows.length === 0) return null;
  const picked = (r: Row) => {
    const clash = clashes.find((c) => `${c.agent}|${c.setting}` === r.key);
    return uses.find((u) => settingOf(u) === r.setting) ?? (clash?.chosen ? useOf(r.setting, clash.chosen) : "");
  };
  return (
    <section aria-label="Settings to choose" className="rounded-lg border border-warn/60 p-3">
      <h3 className="text-sm font-medium text-warn">Whose value should count?</h3>
      <p className="mt-1 text-xs leading-relaxed text-ink-dim">
        Until you pick, nothing changes. Your pick is remembered on this computer. A value of your own that gets
        replaced comes back when you remove the item.
      </p>
      <div className="mt-2 space-y-3">
        {rows.map((r) => (
          <fieldset key={r.key} disabled={busy}>
            <legend className="break-all font-mono text-[13px] text-ink">
              {r.setting}
              {r.agent ? <span className="text-xs text-ink-dim"> in {r.agent}</span> : null}
            </legend>
            <p className="text-xs text-ink-dim">{r.why}</p>
            <div className="mt-1 space-y-0.5">
              {r.options.map((o) => (
                <label
                  key={o.use}
                  className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg px-2 text-xs transition-colors hover:bg-surface sm:min-h-8"
                >
                  <input
                    type="radio"
                    name={r.key}
                    checked={picked(r) === o.use}
                    onChange={() => onChange(answer(uses, r.setting, o.use))}
                    className="h-4 w-4 flex-none"
                  />
                  <span className="min-w-0 break-words text-ink-dim">
                    {o.value ? <span className="break-all font-mono text-ink">{o.value}</span> : null}
                    {o.value ? " — " : ""}
                    {o.label}
                  </span>
                </label>
              ))}
            </div>
          </fieldset>
        ))}
      </div>
    </section>
  );
}

/** What happens to each setting, old and new. */
export function SettingLines({ change, kept }: { change: Change; kept: boolean }) {
  const lines = change.settings ?? [];
  if (lines.length === 0 && !change.notes?.length) return null;
  return (
    <>
      {lines.map((s) => (
        <span key={s.key} className={`block break-all ${kept ? "text-sync" : s.from ? "text-warn" : "text-ink-dim"}`}>
          {s.key}:{" "}
          {kept
            ? "yours is kept"
            : s.list
              ? [s.to && `adds ${s.to}`, s.from && `takes out ${s.from}`].filter(Boolean).join(", ")
              : !s.to
                ? "goes, there was nothing before"
                : s.from
                  ? `${s.from} → ${s.to}`
                  : s.to}
        </span>
      ))}
      {(kept ? [] : (change.notes ?? [])).map((n) => (
        <span key={n} className="block break-words font-sans text-danger">
          {n}
        </span>
      ))}
    </>
  );
}
