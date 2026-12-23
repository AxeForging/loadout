// The address `loadout serve` prints ends in "#" and a key. A browser never
// sends that part to a server. This page keeps it in its own origin's storage,
// which no other port of this machine can read (a cookie would reach them
// all), and api.ts sends it as a header. A key kept longer than its server ran
// opens nothing: the next run has another one.

const slot = "loadout-key";
let kept = ""; // by this tab only: until it has opened something, or without storage

/** Takes the key out of the address bar. Tells whether there was one. */
export function takeKey(): boolean {
  const found = /^#([0-9a-f]{32})$/.exec(location.hash)?.[1];
  if (!found) return false;
  history.replaceState(null, "", location.pathname + location.search);
  // Any website can open an address with a made-up key. It must not take the
  // place of the one that works, so confirmKey stores it.
  kept = found;
  return true;
}

/** The server took this key: other tabs and later visits use it too. */
export function confirmKey(works: string) {
  if (works !== kept) return;
  try {
    localStorage.setItem(slot, works);
    kept = "";
  } catch {
    // This tab goes on with it.
  }
}

/** The server refused this key. Tells whether there is another one to try. */
export function refuseKey(wrong: string): boolean {
  if (wrong === kept) kept = "";
  const other = key();
  return other !== "" && other !== wrong;
}

export function key(): string {
  if (kept) return kept;
  try {
    // Another tab can have opened a newer address.
    return localStorage.getItem(slot) ?? "";
  } catch {
    return "";
  }
}
