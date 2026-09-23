#!/usr/bin/env bash
# What state every unit of a project is in: new, changed, or current.
. "$(dirname "$0")/lib.sh"

project=""
for a in "$@"; do case "$a" in --project=*) project="${a#--project=}" ;; esac; done
[ -n "$project" ] || { echo "error: no project"; exit 1; }
dir="$(project_dir "$project")" || exit 1
[ -d "$dir" ] || { echo "error: no project $project"; exit 1; }

units="$(unit_names "$project")"
if [ -z "$units" ]; then echo "$project has no units yet"; exit 0; fi

while IFS= read -r u; do
    [ -n "$u" ] || continue
    f="$(unit_file "$project" "$u")"
    role="$(spec_field "$f" role)"; [ -n "$role" ] || role="unit"
    src="$(go_source "$project" "$u" "$role")"
    if [ ! -f "$src" ]; then state=new
    elif ! git_in "$dir" rev-parse HEAD >/dev/null; then state=changed
    elif git_in "$dir" diff --quiet HEAD -- "specs/$u.spec"; then state=current
    else state=changed; fi
    printf '%-20s %-8s %s\n' "$u" "$state" "$(spec_field "$f" intent)"
done <<< "$units"
