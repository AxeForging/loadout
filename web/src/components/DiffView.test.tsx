import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { DiffView } from "./DiffView";

afterEach(cleanup);

const diff = "--- /home/me/.claude/skills/x/SKILL.md\n+++ /home/me/.claude/skills/x/SKILL.md (desired)\n@@ -1,2 +1,1 @@\n context\n-my own line\n+store line";

describe("DiffView", () => {
  it("says what each side is, so a kept file does not read as a deletion", () => {
    render(<DiffView diff={diff} legend={{ minus: "your file — kept", plus: "store version — not applied" }} />);

    expect(screen.getByText("− your file — kept")).toBeInTheDocument();
    expect(screen.getByText("+ store version — not applied")).toBeInTheDocument();
    expect(screen.getByText("-my own line")).toBeInTheDocument();
    expect(screen.getByText("+store line")).toBeInTheDocument();
  });

  it("drops the two file-header lines (the same long path twice) but keeps every content line", () => {
    render(<DiffView diff={diff} />);

    expect(screen.queryByText(/SKILL\.md/)).not.toBeInTheDocument();
    expect(screen.getByText("@@ -1,2 +1,1 @@")).toBeInTheDocument();
    expect(screen.getByText("context")).toBeInTheDocument();
    // a removed line that merely starts with dashes is content, not a header
    cleanup();
    render(<DiffView diff={"@@ -1 +1 @@\n---\n+--- yaml"} />);
    expect(screen.getByText("---")).toBeInTheDocument();
    expect(screen.getByText("+--- yaml")).toBeInTheDocument();
  });
});
