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
