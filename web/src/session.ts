// The address `loadout serve` prints ends in "#" and a key. A browser never
// sends that part to a server. This page keeps it in its own origin's storage,
// which no other port of this machine can read (a cookie would reach them
// all), and api.ts sends it as a header. A key kept longer than its server ran
// opens nothing: the next run has another one.

const slot = "loadout-key";
let kept = ""; // only by this tab, in a browser that gives the page no storage

/** Takes the key out of the address bar. Tells whether there was one. */
export function takeKey(): boolean {
  const found = /^#([0-9a-f]{32})$/.exec(location.hash)?.[1];
  if (!found) return false;
  history.replaceState(null, "", location.pathname + location.search);
  try {
    localStorage.setItem(slot, found);
  } catch {
    kept = found;
  }
  return true;
}

export function key(): string {
  try {
    // Another tab can have opened a newer address.
    return localStorage.getItem(slot) ?? kept;
  } catch {
    return kept;
  }
}
