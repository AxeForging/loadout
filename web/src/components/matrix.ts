import type { StatusRow } from "../api";
import { needsAttention, stateOrder } from "./StateBadge";

// The status rows pivoted: one entry per store item, one cell per agent.
export type MatrixItem = { id: string; kind: string; cells: Record<string, string> };

export function pivot(rows: StatusRow[]): { agents: string[]; items: MatrixItem[] } {
  const agents = [...new Set(rows.map((r) => r.agent))];
  const byId = new Map<string, MatrixItem>();
  for (const r of rows) {
    let item = byId.get(r.artifact);
    if (!item) {
      item = { id: r.artifact, kind: r.kind, cells: {} };
      byId.set(r.artifact, item);
    }
    item.cells[r.agent] = r.state;
  }
  return { agents, items: [...byId.values()] };
}

// The one state that best describes an item across all its agents: the most
// urgent one present ("conflict" beats "edited here" beats "update ready"…).
export function worstState(item: MatrixItem): string {
  const present = Object.values(item.cells);
  return stateOrder.find((s) => present.includes(s)) ?? "n/a";
}

export function agentsIn(item: MatrixItem, state: string): string[] {
  return Object.keys(item.cells).filter((a) => item.cells[a] === state);
}

export const ATTENTION = "attention";

// filter is a state id, ATTENTION (anything that differs), or null (all).
export function matches(item: MatrixItem, filter: string | null, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (q && !item.id.toLowerCase().includes(q) && !item.kind.toLowerCase().includes(q)) return false;
  if (!filter) return true;
  const states = Object.values(item.cells);
  return filter === ATTENTION ? states.some(needsAttention) : states.includes(filter);
}
