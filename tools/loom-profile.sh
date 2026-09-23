# loom-profile.sh - aliases for driving loom from your own shell.
#
# Source it from ~/.bashrc:
#     source /home/local/loom/tools/loom-profile.sh
#
# Nothing here is part of the engine. It is sugar over the binary, so your terminal stays your
# terminal - your prompt, your history, your completion - and loom is just something you pipe into.
#
# Set LOOM_EXE before sourcing to override which binary is used.

# Where this file lives, so the paths below work wherever the repo is.
_loom_profile_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# The binary. Newest wins, not first: during development a fresh `make build` is ahead of whatever
# is on PATH, and silently running a stale binary is the most confusing failure there is.
if [ -z "${LOOM_EXE:-}" ]; then
    _loom_candidates=("$_loom_profile_dir/../bin/loom" "$HOME/.local/bin/loom" "$(command -v loom 2>/dev/null)")
    _loom_newest=""
    for _c in "${_loom_candidates[@]}"; do
        [ -n "$_c" ] && [ -x "$_c" ] || continue
        if [ -z "$_loom_newest" ] || [ "$_c" -nt "$_loom_newest" ]; then _loom_newest="$_c"; fi
    done
    [ -n "$_loom_newest" ] && export LOOM_EXE="$(cd "$(dirname "$_loom_newest")" && pwd)/$(basename "$_loom_newest")"
    unset _loom_candidates _loom_newest _c
fi

if [ -z "${LOOM_EXE:-}" ]; then
    echo "loom: no binary found; run 'make build' or set LOOM_EXE" >&2
    return 0 2>/dev/null || exit 0
fi

# The root, so the aliases work from any directory - a project folder of your own is the point.
# Without this, loom walks up from the current directory looking for recipes/ and tools/tools.yaml,
# and from ~/projects/foo it finds nothing. An explicit LOOM_ROOT still wins.
if [ -z "${LOOM_ROOT:-}" ]; then
    export LOOM_ROOT="$(cd "$_loom_profile_dir/.." && pwd)"
fi

# The API key, read from a file rather than written into a profile. Override LOOM_KEY_FILE to point
# somewhere else; if the file is missing, nothing is set and loom says so when a run needs it.
: "${LOOM_KEY_FILE:=$HOME/.secret/openrouter}"
if [ -r "$LOOM_KEY_FILE" ] && [ -z "${OPENROUTER_API_KEY:-}" ]; then
    export OPENROUTER_API_KEY="$(tr -d '\r\n' < "$LOOM_KEY_FILE")"
fi

# A function, not an alias: stdin passes through either way in bash, and a function can be given
# completion.
loom() { command "$LOOM_EXE" "$@"; }

# Run a recipe.
#   lrun go a function that reverses a string
#   lrun ask --in question="how do I wrap an error"
#   cat notes.md | lrun summarize -f -
lrun() { command "$LOOM_EXE" run "$@"; }

# Run a recipe and keep only the result, which is what makes redirection work.
#   lgen go a function that reverses a string > main.go
lgen() { command "$LOOM_EXE" run --quiet "$@"; }

# The catalogues, and the checker.
lrecipes() { command "$LOOM_EXE" recipes "$@"; }
ltools()   { command "$LOOM_EXE" tools "$@"; }
llint()    { command "$LOOM_EXE" lint "$@"; }

# Saved runs: render one, or total a set.
#   ltrace run.jsonl --step code
#   lstats traces/
ltrace() { command "$LOOM_EXE" trace "$@"; }
lstats() { command "$LOOM_EXE" stats "$@"; }

# Build the search index for every corpus the recipes name.
lindex() { command "$LOOM_EXE" index "$@"; }

# Which root, model file and key are in force. Prints whether a key is set, never the key.
lwhich() {
    echo "root:   ${LOOM_ROOT:-<none>}"
    echo "binary: ${LOOM_EXE:-<none>}"
    local models="$LOOM_ROOT/models.json"
    if [ -r "$models" ]; then
        echo "models: $models"
        # BrokenPipeError is ignored: `lwhich | head` closes the pipe early, and a traceback there
        # would look like a failure when nothing went wrong.
        command -v python3 >/dev/null 2>&1 && python3 -c "
import json, sys
try:
    for p in json.load(open('$models')):
        print('    %-10s %-8s %s' % (p.get('name','?'), p.get('kind','openai'), p.get('model','?')))
    sys.stdout.flush()
except BrokenPipeError:
    sys.stderr.close()
except Exception as e:
    print('    unreadable:', e)
"
    else
        echo "models: <none at $models>"
    fi
    if [ -n "${OPENROUTER_API_KEY:-}" ]; then
        echo "key:    OPENROUTER_API_KEY is set (${#OPENROUTER_API_KEY} characters)"
    else
        echo "key:    OPENROUTER_API_KEY is NOT set"
    fi
}

# ---- completion -----------------------------------------------------------------------------
# Recipe and tool names come from loom itself, so completion cannot drift from what is declared.
# Both listings print a header line and then one row per item, name first.
_loom_names() {
    command "$LOOM_EXE" "$1" 2>/dev/null | tail -n +2 | awk '{print $1}' | grep -v '^$'
}

_loom_complete_recipes() {
    local cur="${COMP_WORDS[COMP_CWORD]}"
    # Only the first argument is a recipe name; after that it is the operator's words.
    if [ "$COMP_CWORD" -eq 1 ]; then
        COMPREPLY=($(compgen -W "$(_loom_names recipes)" -- "$cur"))
    fi
}

_loom_complete_verbs() {
    local cur="${COMP_WORDS[COMP_CWORD]}"
    if [ "$COMP_CWORD" -eq 1 ]; then
        COMPREPLY=($(compgen -W "run lint recipes tools trace stats index help" -- "$cur"))
    elif [ "${COMP_WORDS[1]}" = "run" ] && [ "$COMP_CWORD" -eq 2 ]; then
        COMPREPLY=($(compgen -W "$(_loom_names recipes)" -- "$cur"))
    fi
}

if [ -n "${BASH_VERSION:-}" ]; then
    complete -F _loom_complete_verbs loom
    complete -F _loom_complete_recipes lrun lgen
fi

unset _loom_profile_dir
echo "loom: lrun lgen lrecipes ltools llint ltrace lstats lindex lwhich   (root ${LOOM_ROOT})"
