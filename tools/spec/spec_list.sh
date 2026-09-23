#!/usr/bin/env bash
# Print every unit in a project with its intent and state, so a model writing a new spec can see
# what already exists rather than inventing a second copy of something next door.
. "$(dirname "$0")/lib.sh"

project=""
for a in "$@"; do case "$a" in --project=*) project="${a#--project=}" ;; esac; done
[ -n "$project" ] || { echo "error: no project"; exit 1; }

dir="$(project_dir "$project")" || exit 1
[ -d "$dir" ] || { echo "error: no project $project"; exit 1; }

units="$(unit_names "$project")"
if [ -z "$units" ]; then echo "$project has no units yet"; exit 0; fi

echo "$project:"
while IFS= read -r u; do
    [ -n "$u" ] || continue
    f="$(unit_file "$project" "$u")"
    intent="$(spec_field "$f" intent)"
    role="$(spec_field "$f" role)"
    [ -n "$role" ] && role=" [$role]"
    printf '  %-20s%s %s\n' "$u" "$role" "$intent"
done <<< "$units"
