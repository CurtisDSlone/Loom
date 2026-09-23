#!/usr/bin/env bash
# Create a project in the workspace by copying a template.
#
# The template is a real directory under templates/, not text built into this script: what a new
# project starts as is something you can open, read and change without touching the tool.
#
# {{name}} becomes the project's name and {{Name}} its capitalised form, in every file including
# the dotfiles - so .gitignore names the right binary and session.md names the right project.
. "$(dirname "$0")/lib.sh"

name=""; template="go"
for a in "$@"; do case "$a" in
    --name=*)     name="${a#--name=}" ;;
    --template=*) template="${a#--template=}" ;;
esac; done
[ -n "$name" ] || { echo "error: no name"; exit 1; }
case "$template" in *[!a-z0-9_]*|"") echo "error: $template is not a template name"; exit 1 ;; esac

src="${LOOM_ROOT:?the engine sets this}/templates/$template"
[ -d "$src" ] || { echo "error: no template $template under templates/"; exit 1; }

dir="$(project_dir "$name")" || exit 1
if [ -d "$dir" ]; then echo "error: $name already exists"; exit 1; fi

# Capitalise the first letter for {{Name}}, leaving the rest alone.
Name="$(printf '%s' "${name:0:1}" | tr '[:lower:]' '[:upper:]')${name:1}"

mkdir -p "$dir"
cp -r "$src/." "$dir/"
mkdir -p "$dir/specs" "$dir/src"

# Substitute in every text file the template holds. A binary is copied untouched.
while IFS= read -r f; do
    if grep -Iq . "$f" 2>/dev/null; then
        sed -i "s/{{name}}/$name/g; s/{{Name}}/$Name/g" "$f"
    fi
done < <(find "$dir" -type f -not -path '*/.git/*')

ensure_git "$dir"
echo "created $dir from templates/$template"
find "$dir" -type f -not -path '*/.git/*' -printf '  %P\n' | sort
echo "PROJECT_DIR=$dir" >> "${LOOM_ENV:-/dev/null}"
