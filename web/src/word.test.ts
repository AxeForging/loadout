import { describe, expect, it } from "vitest";
import { cameFrom, word } from "./word";

describe("word", () => {
  it.each([
    ["alpha", "alpha"],
    ["skills/a_b.md", "skills/a_b.md"],
    ["a b;touch RAN", "'a b;touch RAN'"],
    ["$(touch RAN)", "'$(touch RAN)'"],
    ["it's", `'it'\\''s'`],
    ["=ls", "'=ls'"],
    ["a\nb", "'a\nb'"],
    ["a\n", "'a\n'"],
    ["", "''"],
    // Quotes don't keep a name from being read as an option.
    ["--yes", "<name>"],
    ["-y", "<name>"],
  ])("%j is one word in a shell", (name, want) => expect(word(name)).toBe(want));
});

describe("cameFrom", () => {
  it("knows whose an item is, also after their repo dropped it", () => {
    expect(cameFrom("source:team")).toBe("team");
    expect(cameFrom("dropped-by:team")).toBe("team (which no longer has it)");
    expect(cameFrom("local")).toBe("");
    expect(cameFrom(undefined)).toBe("");
  });
});
