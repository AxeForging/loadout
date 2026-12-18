#!/bin/sh
# govulncheck, split by what this repository can fix (spec #28, R13). Used by `make vuln`,
# the pre-push hook and CI.
#   - a dependency vulnerability loadout's code calls: listed, exit 3 (the fix is a bump here)
#   - the Go standard library: listed with the Go that fixes it, exit 0 (it arrives with a
#     newer Go in nixpkgs: `nix flake update`)
#   - imported or required but never called: listed as informational, as govulncheck does
# govulncheck itself failing (offline, broken build) exits with its own non-zero code.
# In GitHub Actions the report also goes to the job summary.

if ! command -v jq >/dev/null 2>&1; then
  echo "vuln: jq not installed (the Nix dev shell has it): plain govulncheck, standard-library findings fail too"
  exec govulncheck ./...
fi

json=$(govulncheck -format json ./...) || exit $?

# One row per vulnerability and module, at the deepest level any finding reached:
# 2 called (trace[0] names a function), 1 imported (a package), 0 required (module only).
rows=$(printf '%s\n' "$json" | jq -rs '
  (map(select(.osv) | {key: .osv.id, value: .osv.summary}) | from_entries) as $summary
  | [.[] | select(.finding) | .finding
      | {id: .osv, module: .trace[0].module, version: .trace[0].version,
         fixed: (.fixed_version // ""),
         level: (if .trace[0].function then 2 elif .trace[0].package then 1 else 0 end)}]
  | group_by([.id, .module]) | map(max_by(.level))
  | .[] | [.level, .module, .id, .version, .fixed, ($summary[.id] // "")] | @tsv') || exit 2

report=$(printf '%s\n' "$rows" | awk -F '\t' '
  function go(v) { if (v == "") return "no released Go yet"; sub(/^v/, "", v); return "Go " v }
  $1 == "" { next }
  $2 == "stdlib" && $1 == 2 { std = std sprintf("  %s  %s\n    fixed in %s; arrives with a nixpkgs update (`nix flake update`)\n", $3, $6, go($5)) }
  $2 == "stdlib" && $1 < 2  { stdi = stdi sprintf("  %s  fixed in %s\n", $3, go($5)) }
  $2 != "stdlib" && $1 == 2 { dep = dep sprintf("  %s  %s %s -> %s\n    %s\n", $3, $2, $4, ($5 == "" ? "no fix yet" : $5), $6) }
  $2 != "stdlib" && $1 < 2  { depi = depi sprintf("  %s  %s %s -> %s\n", $3, $2, $4, ($5 == "" ? "no fix yet" : $5)) }
  END {
    if (dep != "")  printf "Dependencies, called by loadout (fix: bump the module):\n%s", dep
    if (std != "")  printf "Go standard library, called by loadout (does not fail this check):\n%s", std
    if (depi != "") printf "Dependencies, imported or required but not called (informational):\n%s", depi
    if (stdi != "") printf "Go standard library, imported but not called (informational):\n%s", stdi
    if (dep std depi stdi == "") print "No known vulnerabilities."
  }')

printf '%s\n' "$report"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  fence='```'
  printf '### govulncheck\n\n%s\n%s\n%s\n' "$fence" "$report" "$fence" >>"$GITHUB_STEP_SUMMARY"
fi

if printf '%s\n' "$rows" | awk -F '\t' '$1 == 2 && $2 != "stdlib" { found = 1 } END { exit !found }'; then
  exit 3
fi
exit 0
