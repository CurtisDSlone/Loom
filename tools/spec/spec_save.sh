#!/usr/bin/env bash
# Add one unit's spec to a project. stdin holds the spec text; the file is named from its name line.
#
# Refuses a name the project already uses, a uses: naming a unit that does not exist, and a second
# entry unit - a spec that would not hold together comes back for repair rather than being saved.
. "$(dirname "$0")/lib.sh"

project=""
for a in "$@"; do case "$a" in --project=*) project="${a#--project=}" ;; esac; done
[ -n "$project" ] || { echo "error: no project"; exit 1; }
dir="$(project_dir "$project")" || exit 1
[ -d "$dir" ] || { echo "error: no project $project"; exit 1; }

tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT
sed -e '1s/^\xEF\xBB\xBF//' > "$tmp"
# The model fences its output often enough that stripping one is a guard, not a courtesy.
if grep -q '^```' "$tmp"; then
    sed -n '/^```/,/^```/p' "$tmp" | sed '1d;$d' > "$tmp.u" && mv "$tmp.u" "$tmp"
fi

name="$(spec_field "$tmp" name)"
[ -n "$name" ] || { echo "error: the spec has no name: line"; exit 1; }
case "$name" in *[!A-Za-z0-9_]*) echo "error: $name is not a unit name"; exit 1 ;; esac

target="$(unit_file "$project" "$name")" || exit 1
if [ -f "$target" ]; then echo "error: $project already has a unit called $name"; exit 1; fi

role="$(spec_field "$tmp" role)"
if [ "$role" = "entry" ]; then
    for u in $(unit_names "$project"); do
        if [ "$(spec_field "$(unit_file "$project" "$u")" role)" = "entry" ]; then
            echo "error: $project already has an entry unit ($u); a program has exactly one"; exit 1
        fi
    done
fi

uses="$(spec_field "$tmp" uses)"
if [ -n "$uses" ] && [ "$uses" != "none" ]; then
    for u in ${uses//,/ }; do
        u="$(printf '%s' "$u" | tr -d ' ')"
        [ -n "$u" ] || continue
        if [ ! -f "$(unit_file "$project" "$u")" ]; then
            echo "error: uses: names $u, which $project does not have"; exit 1
        fi
    done
fi

mkdir -p "$(dirname "$target")"
cp "$tmp" "$target"
echo "saved $name to specs/$name.spec"
echo "UNIT=$name" >> "${LOOM_ENV:-/dev/null}"
