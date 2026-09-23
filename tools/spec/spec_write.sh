#!/usr/bin/env bash
# Write a unit's source into a project and build it.
#
# stdin holds the file, optionally fenced. The SCRIPT decides the path from the unit's role - the
# model never names a file.
#
# If the build fails, every file goes back exactly as it was. A failed build leaving half-written
# source behind is worse than no change: the next run would read it as the current state.
. "$(dirname "$0")/lib.sh"

project=""; unit=""
for a in "$@"; do case "$a" in
    --project=*) project="${a#--project=}" ;;
    --unit=*)    unit="${a#--unit=}" ;;
esac; done
[ -n "$project" ] && [ -n "$unit" ] || { echo "error: project and unit are required"; exit 1; }

dir="$(project_dir "$project")" || exit 1
f="$(unit_file "$project" "$unit")" || exit 1
[ -f "$f" ] || { echo "error: no unit $unit in $project"; exit 1; }

role="$(spec_field "$f" role)"; [ -n "$role" ] || role="unit"
src="$(go_source "$project" "$unit" "$role")"

tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT
sed -e '1s/^\xEF\xBB\xBF//' > "$tmp"
if grep -q '^```' "$tmp"; then
    sed -n '/^```/,/^```/p' "$tmp" | sed '1d;$d' > "$tmp.u" && mv "$tmp.u" "$tmp"
fi
if ! grep -qE '^[[:space:]]*package[[:space:]]+[a-z]' "$tmp"; then
    echo "error: the code has no package clause"; exit 1
fi

# Keep what was there, so a failed build can put it back.
backup=""
if [ -f "$src" ]; then backup="$(mktemp)"; cp "$src" "$backup"; fi
mkdir -p "$(dirname "$src")"
cp "$tmp" "$src"

out="$(cd "$dir" && gofmt -e "src/$(basename "$src")" 2>&1 >/dev/null)"
if [ -n "$out" ]; then
    if [ -n "$backup" ]; then cp "$backup" "$src"; rm -f "$backup"; else rm -f "$src"; fi
    echo "${out//$dir\//}"
    exit 1
fi
out="$(cd "$dir" && go build -o /dev/null ./... 2>&1)"
status=$?
if [ $status -ne 0 ]; then
    if [ -n "$backup" ]; then cp "$backup" "$src"; rm -f "$backup"; else rm -f "$src"; fi
    echo "${out//$dir\//}"
    echo "[the files were put back as they were]"
    exit 1
fi
out="$(cd "$dir" && go vet ./... 2>&1)"
if [ $? -ne 0 ]; then
    if [ -n "$backup" ]; then cp "$backup" "$src"; rm -f "$backup"; else rm -f "$src"; fi
    echo "${out//$dir\//}"
    echo "[the files were put back as they were]"
    exit 1
fi
rm -f "$backup"
echo "OK"
echo "wrote ${src#"$LOOM_WORKSPACE/"}"
