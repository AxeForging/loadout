import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { WhatRuns } from "./WhatRuns";

const file = { name: "run.sh", lines: 2, bytes: 20, sha256: "ab" };
const notice = { artifact: "guard", kind: "hook", does: "runs" as const, what: "run.sh on pre-tool" };

it("shows the whole script a hook starts", () => {
  render(<WhatRuns notices={[{ ...notice, files: [{ ...file, text: "#!/bin/sh\necho one\n" }] }]} />);
  expect(screen.getByRole("group", { name: "What run.sh runs" })).toHaveTextContent("#!/bin/sh echo one");
});

it("says how long a long one is and where to read it, and names one that is no text", () => {
  const files = [
    { ...file, lines: 340, bytes: 9000, path: "/store/hooks/guard/run.sh" },
    { ...file, name: "tool", bytes: 77, binary: true, path: "/store/hooks/guard/tool" },
  ];
  render(<WhatRuns notices={[{ ...notice, files }]} />);
  expect(screen.getByText(/too long to show here \(340 lines\), 9000 bytes.*\/store\/hooks\/guard\/run\.sh/)).toBeVisible();
  expect(screen.getByText(/tool: not text, so nobody can read what it does/)).toBeVisible();
});

it("shows a script once, with all it goes to, and a different one in full", () => {
  const shared = { ...file, text: "echo shared\n", agents: ["claude-code", "cursor"] };
  render(
    <WhatRuns
      notices={[
        { ...notice, agents: ["claude-code"], what: "PreToolUse" },
        { ...notice, agents: ["cursor"], what: "preToolUse", files: [shared] },
        { ...notice, agents: ["codex"], what: "Codex", files: [{ ...file, text: "echo One\n", agents: ["codex"] }] },
        { ...notice, agents: ["codex"], what: "long", files: [{ ...file, name: "tool", lines: 340, agents: ["codex"] }] },
      ]}
    />,
  );
  expect(screen.getByText(/run\.sh, the same for claude-code, cursor \(2 lines\):/)).toBeVisible();
  expect(screen.getByRole("group", { name: "What run.sh, only for codex runs" })).toHaveTextContent("echo One");
  expect(screen.getByText(/tool, only for codex: too long/)).toBeVisible();
  expect(screen.getAllByText(/echo shared/)).toHaveLength(1);
});
