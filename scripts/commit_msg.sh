#!/bin/sh
# The commit-msg hook: is the subject (first line) of the message in file $1 a Conventional
# Commit? Same rule as the pr-title-lint action CI runs on the PR title.
msg=$(head -n 1 "$1")
if ! printf '%s\n' "$msg" | grep -qE "^(feat|fix|docs|style|refactor|test|chore|build|ci|perf|revert)(\(.+\))?(!)?: .+"; then
  echo "Error: the first line of a commit message must follow Conventional Commits, e.g.:"
  echo "  feat: add sync command"
  echo "  fix(engine): classify block drift correctly"
  echo "  feat(sync)!: keep local edits"
  exit 1
fi
