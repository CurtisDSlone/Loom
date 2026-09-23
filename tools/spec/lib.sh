# lib.sh - what every spec tool shares. Sourced, never run.
#
# The rule these tools exist to keep: the model names a unit, and the SCRIPT decides every path.
# A unit name is checked against a pattern before it reaches here, and nothing below ever builds a
# path from anything else a model wrote.

set -uo pipefail

: "${LOOM_WORKSPACE:?the engine sets this}"

# project_dir echoes the directory for a project, refusing anything that is not a plain name.
project_dir() {
    local name="$1"
    case "$name" in
        *[!A-Za-z0-9_]*|"") echo "error: $name is not a project name" >&2; return 1 ;;
    esac
    echo "$LOOM_WORKSPACE/$name"
}

# unit_file echoes where a unit's spec lives.
unit_file() {
    local proj="$1" unit="$2"
    case "$unit" in
        *[!A-Za-z0-9_]*|"") echo "error: $unit is not a unit name" >&2; return 1 ;;
    esac
    echo "$(project_dir "$proj")/specs/$unit.spec"
}

# spec_field echoes one header field of a spec file.
spec_field() {
    local file="$1" field="$2"
    sed -n "s/^${field}:[[:space:]]*//p" "$file" | head -1
}

# unit_names lists every unit in a project, one per line.
unit_names() {
    local dir; dir="$(project_dir "$1")/specs"
    [ -d "$dir" ] || return 0
    find "$dir" -maxdepth 1 -name '*.spec' -printf '%f\n' 2>/dev/null | sed 's/\.spec$//' | sort
}

# go_source echoes the source file for a unit: the entry unit is main.go, everything else is named
# after itself. The script decides this, never the model.
go_source() {
    local proj="$1" unit="$2" role="$3"
    local dir; dir="$(project_dir "$proj")/src"
    if [ "$role" = "entry" ]; then echo "$dir/main.go"; else echo "$dir/$(lower "$unit").go"; fi
}

lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }

# git_in runs git inside a project, quietly. A project keeps its own history so a unit can be
# committed and a spec change can be told from a code change.
git_in() {
    local dir="$1"; shift
    git -C "$dir" "$@" 2>/dev/null
}

# ensure_git makes a project a repository on first use, so spec_commit has somewhere to commit.
ensure_git() {
    local dir="$1"
    [ -d "$dir/.git" ] && return 0
    git -C "$dir" init -q 2>/dev/null || return 1
    git -C "$dir" config user.email "loom@localhost" 2>/dev/null
    git -C "$dir" config user.name "loom" 2>/dev/null
    git -C "$dir" add -A 2>/dev/null
    git -C "$dir" commit -q -m "the project as loom made it" 2>/dev/null
    return 0
}
