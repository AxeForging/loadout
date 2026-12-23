/**
 * Quotes what a shell would take apart or act on, for commands to copy: a repo picks its own names. One that starts
 * with a dash would be read as an option, so it is left to fill in. Same as safetext.Word in Go.
 */
export const word = (s: string) => (s.startsWith("-") ? "<name>" : quote(s));

/** The same for a name in a sentence: people copy that along with the command below it. */
export const quote = (s: string) => (/^[\w\-./:@,][\w\-./:@,=]*$/.test(s) ? s : `'${s.replaceAll("'", `'\\''`)}'`);

/** The repo an item was taken from, "" for one of your own. */
export function cameFrom(origin = ""): string {
  const [, how, name] = /^(source|dropped-by):(.*)$/.exec(origin) ?? [];
  return how === "dropped-by" ? `${name} (which no longer has it)` : (name ?? "");
}
