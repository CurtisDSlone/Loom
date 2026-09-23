#!/usr/bin/env bash
# Create a Go project in the workspace. The model supplies a name; this script decides the location.
#
# That split is the pattern that makes writing safe: a name is checked against a pattern, and the
# directory it lands in is the workspace, never anywhere the value could point.
set -euo pipefail

name=""
kind="cmd"
for arg in "$@"; do
  case "$arg" in
    --name=*) name="${arg#--name=}" ;;
    --kind=*) kind="${arg#--kind=}" ;;
  esac
done

[ -n "$name" ] || { echo "error: no name"; exit 1; }
case "$name" in
  *[!A-Za-z0-9_]*|"") echo "error: bad name"; exit 1 ;;
esac

ws="${LOOM_WORKSPACE:?the engine sets this}"
dir="$ws/$name"
mkdir -p "$dir"

cat > "$dir/go.mod" <<MOD
module $name

go 1.26
MOD

if [ "$kind" = "library" ]; then
  cat > "$dir/$name.go" <<LIB
package $name

// Hello is a placeholder.
func Hello() string { return "$name" }
LIB
else
  cat > "$dir/main.go" <<CMD
package main

import "fmt"

func main() {
	fmt.Println("$name")
}
CMD
fi

echo "created $dir ($kind)"
echo "PROJECT_DIR=$dir" >> "${LOOM_ENV:-/dev/null}"
