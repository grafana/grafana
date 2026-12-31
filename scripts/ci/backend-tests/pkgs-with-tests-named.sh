#!/usr/bin/env bash
set -euo pipefail

usage() {
    {
        echo "pkgs-with-tests-named.sh: Find packages with tests in them, filtered by the test names."
        echo "usage: $0 [-h] [-d <directory>] [-t <tags>] -b <beginning_with> [-i] [-s]"
        echo
        echo "  -h: Show this help message."
        echo "  -b: Tests beginning with this name will be included."
        echo "      Can only be used once. If not specified, all directories will be included."
        echo "  -d: The directory to find packages with tests in."
        echo "      Can be a path or a /... style pattern."
        echo "      Can be repeated to specify multiple directories."
        echo "      Default: ./..."
        echo "  -t: Build tags to resolve packages with."
        echo "      A /... pattern only expands to packages that build under these tags, so"
        echo "      this must match the tags the tests will be run with."
        echo "  -i: Print discovered package import paths instead of directories."
        echo "  -s: Split final package list with spaces rather than newlines."
    } >&2
}

beginningWith=""
dirs=()
tags=""
s=0
import_paths=0
while getopts ":hb:c:d:ist:" opt; do
    case $opt in
        h)
            usage
            exit 0
            ;;
        b)
            beginningWith="$OPTARG"
            ;;
        d)
            dirs+=("$OPTARG")
            ;;
        i)
            import_paths=1
            ;;
        s)
            s=1
            ;;
        t)
            tags="$OPTARG"
            ;;
        *)
            usage
            exit 1
            ;;
    esac
done
shift $((OPTIND - 1))

if [[ ${#dirs[@]} -eq 0 ]]; then
    readarray -t dirs <<< "$(find . -type f -name 'go.mod' | sed 's|/go\.mod$|/...|')"
fi
if [ -z "$beginningWith" ]; then
    for pkg in "${dirs[@]}"; do
        if [ $s -eq 1 ]; then
            printf "%s " "$pkg"
        else
            printf "%s\n" "$pkg"
        fi
    done
    exit 0
fi

GO_LIST_ARGS=(-f '{{.ImportPath}}{{"\t"}}{{.Dir}}' -e)
if [ -n "$tags" ]; then
    GO_LIST_ARGS+=(-tags "$tags")
fi

packages=$(go list "${GO_LIST_ARGS[@]}" "${dirs[@]}")
# Scan all test files, including build-tagged ones, without starting find and
# grep for every package. Keep the package order from go list.
shopt -s nullglob dotglob
while IFS=$'\t' read -r import_path dir; do
    if [[ -z "$dir" ]]; then
        continue
    fi

    pkg=$dir
    if (( import_paths )); then
        pkg=$import_path
    fi
    for file in "$dir"/*_test.go; do
        [[ -f "$file" && ! -L "$file" ]] || continue
        printf '%s\t%s\n' "$pkg" "$file"
    done
done <<< "$packages" | LC_ALL=C awk -F '\t' -v pattern="^func $beginningWith" -v spaces="$s" '
    !matched[$1] {
        while ((getline line < $2) > 0) {
            if (line ~ pattern) {
                printf "%s%s", $1, (spaces ? " " : "\n")
                matched[$1] = 1
                break
            }
        }
        close($2)
    }
'
