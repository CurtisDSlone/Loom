#!/usr/bin/env bash
# Print one unit's spec, its role, or its state.
#
# State is git's to decide, never the model's:
#   new      no source file yet
#   changed  the spec moved since the code was committed
#   current  it has not
. "$(dirname "$0")/lib.sh"

project=""; unit=""; part="spec"
for a in "$@"; do case "$a" in
    --project=*) project="${a#--project=}" ;;
    --unit=*)    unit="${a#--unit=}" ;;
    --part=*)    part="${a#--part=}" ;;
esac; done
[ -n "$project" ] && [ -n "$unit" ] || { echo "error: project and unit are required"; exit 1; }

f="$(unit_file "$project" "$unit")" || exit 1
[ -f "$f" ] || { echo "error: no unit $unit in $project"; exit 1; }
dir="$(project_dir "$project")"
role="$(spec_field "$f" role)"; [ -n "$role" ] || role="unit"

case "$part" in
    spec) cat "$f" ;;
    role) echo "$role" ;;
    state)
        src="$(go_source "$project" "$unit" "$role")"
        if [ ! -f "$src" ]; then echo new; exit 0; fi
        # A spec newer than the last commit that touched it means the spec moved and the code has
        # not caught up.
        if ! git_in "$dir" rev-parse HEAD >/dev/null; then echo changed; exit 0; fi
        if git_in "$dir" diff --quiet HEAD -- "specs/$unit.spec"; then echo current; else echo changed; fi
        ;;
    source)
        src="$(go_source "$project" "$unit" "$role")"
        [ -f "$src" ] && cat "$src" || echo "[$unit has no source yet]"
        ;;
    diff)
        git_in "$dir" diff HEAD -- "specs/$unit.spec" || echo "[no spec change since the last commit]"
        ;;
    *) echo "error: part is spec, role, state, source or diff"; exit 1 ;;
esac
