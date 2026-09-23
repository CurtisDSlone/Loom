#!/usr/bin/env bash
# Commit a unit's spec and code together, so the next run can tell a spec change from a code change.
. "$(dirname "$0")/lib.sh"

project=""; unit=""
for a in "$@"; do case "$a" in
    --project=*) project="${a#--project=}" ;;
    --unit=*)    unit="${a#--unit=}" ;;
esac; done
[ -n "$project" ] && [ -n "$unit" ] || { echo "error: project and unit are required"; exit 1; }

dir="$(project_dir "$project")" || exit 1
[ -d "$dir" ] || { echo "error: no project $project"; exit 1; }
ensure_git "$dir"

git_in "$dir" add -A
if git_in "$dir" diff --cached --quiet; then echo "nothing to commit"; exit 0; fi
git_in "$dir" commit -q -m "$unit: written from its spec"
echo "committed $unit"
git_in "$dir" log --oneline -1
