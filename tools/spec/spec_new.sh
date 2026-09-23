#!/usr/bin/env bash
# Create a Go project in the workspace, ready for specs.
. "$(dirname "$0")/lib.sh"

name=""
for a in "$@"; do case "$a" in --name=*) name="${a#--name=}" ;; esac; done
[ -n "$name" ] || { echo "error: no name"; exit 1; }

dir="$(project_dir "$name")" || exit 1
if [ -d "$dir" ]; then echo "error: $name already exists"; exit 1; fi

mkdir -p "$dir/specs" "$dir/src"
cat > "$dir/go.mod" <<MOD
module $name

go 1.26
MOD
cat > "$dir/.gitignore" <<IGN
$name
IGN
ensure_git "$dir"
echo "created $dir"
echo "PROJECT_DIR=$dir" >> "${LOOM_ENV:-/dev/null}"
