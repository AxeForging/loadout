#!/bin/sh
# One lefthook check, never a blocker on a slow or offline machine:
#   scripts/hook.sh <hook> <seconds> <program> [args...]
# A missing <program> (no Nix shell), a run over <seconds>, or govulncheck unable to reach
# its database prints one line and passes. Real findings fail. CI runs every check uncapped.
hook=$1
cap=$2
shift 2
prog=$1

if ! command -v "$prog" >/dev/null 2>&1; then
  echo "$hook: $prog not installed, skipping (the Nix dev shell has it; CI still runs it)"
  exit 0
fi

capped() {
  if command -v timeout >/dev/null 2>&1; then
    timeout "$cap" "$@"
  else
    "$@" # no timeout(1): macOS outside the Nix shell
  fi
}

if [ "$prog" = govulncheck ]; then
  out=$(capped "$@" 2>&1)
  code=$?
  case $code in
    0) exit 0 ;;
    3) printf '%s\n' "$out"; exit 1 ;; # vulnerabilities found
    124) ;;
    *)
      echo "$hook: govulncheck couldn't check (offline?), skipped: $(printf '%s\n' "$out" | head -n 1)"
      exit 0
      ;;
  esac
else
  capped "$@"
  code=$?
fi

if [ "$code" -eq 124 ]; then
  echo "$hook: $prog took over ${cap}s, skipped (CI still runs it)"
  exit 0
fi
exit "$code"
