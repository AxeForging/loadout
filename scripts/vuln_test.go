// Package scripts holds tests for the repository's shell scripts.
package scripts

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// runVuln runs scripts/vuln.sh with a fake govulncheck first on PATH. The fake prints
// fixture (recorded `govulncheck -format json` output) and exits with fakeExit.
// pathRest is appended after the fake's directory.
func runVuln(t *testing.T, fixture string, fakeExit int, pathRest string, env ...string) (string, int) {
	t.Helper()
	bin := t.TempDir()
	body := "#!/bin/sh\n"
	if fixture != "" {
		abs, err := filepath.Abs(filepath.Join("testdata", fixture))
		if err != nil {
			t.Fatal(err)
		}
		body += "cat '" + abs + "'\n"
	}
	body += "echo \"fake govulncheck $*\" >&2\nexit " + strconv.Itoa(fakeExit) + "\n"
	if err := os.WriteFile(filepath.Join(bin, "govulncheck"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "vuln.sh")
	cmd.Env = append([]string{"PATH=" + bin + pathRest, "HOME=" + t.TempDir()}, env...)
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exitErr):
		return string(out), exitErr.ExitCode()
	default:
		t.Fatalf("running vuln.sh: %v\n%s", err, out)
		return "", 0
	}
}

// withJQ is the PATH tail for runs that need jq and awk; skips when jq is missing
// (plain-Go machines without it; the Nix shell and CI always have it).
func withJQ(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH (the Nix dev shell has it)")
	}
	return ":" + os.Getenv("PATH")
}

func mustContain(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func TestVuln_NoFindings_PassesAndSaysSo(t *testing.T) {
	out, code := runVuln(t, "vuln_none.json", 0, withJQ(t))
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	mustContain(t, out, "No known vulnerabilities.")
}

func TestVuln_StdlibOnly_PassesAndListsEachWithItsGoFix(t *testing.T) {
	out, code := runVuln(t, "vuln_stdlib.json", 0, withJQ(t))
	if code != 0 {
		t.Fatalf("stdlib findings must not fail: exit %d\n%s", code, out)
	}
	mustContain(t, out,
		"Go standard library, called by loadout (does not fail this check):",
		"GO-2026-7037", "GO-2026-7038", "GO-2026-7039", "GO-2026-7052",
		"Excessive memory consumption from unused JSON errors",
		"fixed in Go 1.27.5; arrives with a nixpkgs update (`nix flake update`)",
		"Go standard library, imported but not called (informational):",
	)
	if strings.Contains(out, "Dependencies") {
		t.Errorf("no dependency section expected:\n%s", out)
	}
	// One entry per vulnerability, however many call paths reach it.
	if n := strings.Count(out, "GO-2026-7038"); n != 1 {
		t.Errorf("GO-2026-7038 listed %d times, want 1:\n%s", n, out)
	}
}

func TestVuln_CalledDependency_FailsWithModuleAndFixVersion(t *testing.T) {
	out, code := runVuln(t, "vuln_dep.json", 0, withJQ(t))
	if code != 3 {
		t.Fatalf("exit %d, want 3:\n%s", code, out)
	}
	mustContain(t, out,
		"Dependencies, called by loadout (fix: bump the module):",
		"GO-2022-1059  golang.org/x/text v0.3.7 -> v0.3.8",
	)
}

func TestVuln_StdlibAndDependency_FailsAndListsBoth(t *testing.T) {
	out, code := runVuln(t, "vuln_both.json", 0, withJQ(t))
	if code != 3 {
		t.Fatalf("exit %d, want 3:\n%s", code, out)
	}
	mustContain(t, out, "GO-2022-1059  golang.org/x/text v0.3.7 -> v0.3.8", "GO-2026-7038", "fixed in Go 1.27.5")
}

func TestVuln_DependencyNotCalled_StaysInformational(t *testing.T) {
	out, code := runVuln(t, "vuln_dep_imported.json", 0, withJQ(t))
	if code != 0 {
		t.Fatalf("an imported-only dependency finding must not fail: exit %d\n%s", code, out)
	}
	mustContain(t, out, "Dependencies, imported or required but not called (informational):", "GO-2022-1059")
}

func TestVuln_GovulncheckFails_PassesItsExitCodeOn(t *testing.T) {
	out, code := runVuln(t, "", 1, withJQ(t))
	if code != 1 {
		t.Fatalf("exit %d, want govulncheck's 1:\n%s", code, out)
	}
	if strings.Contains(out, "No known vulnerabilities") {
		t.Errorf("a failed scan must not read as clean:\n%s", out)
	}
}

func TestVuln_WritesTheJobSummaryInCI(t *testing.T) {
	summary := filepath.Join(t.TempDir(), "summary.md")
	_, code := runVuln(t, "vuln_stdlib.json", 0, withJQ(t), "GITHUB_STEP_SUMMARY="+summary)
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	b, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, string(b), "### govulncheck", "GO-2026-7052", "fixed in Go 1.27.5")
}

func TestVuln_WithoutJQ_RunsPlainGovulncheckAndKeepsItsExitCode(t *testing.T) {
	// PATH holds only the fake: no jq, so the script falls back to `govulncheck ./...`.
	out, code := runVuln(t, "", 3, "")
	if code != 3 {
		t.Fatalf("exit %d, want the fake's 3:\n%s", code, out)
	}
	mustContain(t, out, "jq not installed", "fake govulncheck ./...")
}
