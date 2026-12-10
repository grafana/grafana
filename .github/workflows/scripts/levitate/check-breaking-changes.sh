#!/usr/bin/env bash

# Find package directories
PACKAGES=$(ls -d ./packages/*/)
EXIT_CODE=0
GITHUB_MESSAGE=""
SKIP_PACKAGES=("grafana-eslint-rules" "grafana-plugin-configs" "grafana-o11y-ds-frontend" "grafana-sql" "grafana-openapi")

# Compares two type entry points with Levitate and records any possible breaking change under the given label.
compare_types() {
  local label="$1" prev="$2" current="$3" status report

  echo ""
  echo ""
  echo "$label"
  echo "================================================="
  # Levitate must not read stdin: the loops that call this function read their items from it.
  pnpm exec levitate compare --prev "$prev" --current "$current" --json >data.json </dev/null
  status=$?
  report=$(node ./.github/workflows/scripts/levitate/levitate-parse-json-report.js)
  if [ "$status" -gt 0 ]; then
    record_breaking "$label" "$report"
  fi
}

# Records a possible breaking change under the given label, with an HTML report.
record_breaking() {
  EXIT_CODE=1
  GITHUB_MESSAGE="${GITHUB_MESSAGE}**<code>$1</code>** has possible breaking changes<br />"
  GITHUB_LEVITATE_MARKDOWN+="<h3>$1</h3>$2<br>"
}

# Succeeds if an extracted package has the root type entry point that Levitate reads: the "types" (or "typings")
# field of package.json, or index.d.ts.
has_root_types() {
  [[ -n $(jq -r '.types // .typings // empty' "$1/package.json") || -f "$1/index.d.ts" ]]
}

# Prints the type definition file of each subpath export of a package.json, as "<subpath><TAB><file>".
# Pattern exports (with "*") map many files and Levitate compares one file, so they are left out.
subpath_types() {
  jq -r '.exports // {} | to_entries[]
    | select(.key != "./package.json")
    | [.key, ((.value | objects | (.import.types // .types // .require.types)) // empty)]
    | select(length == 2)
    | select(all(.[]; contains("*") | not))
    | @tsv' "$1"
}

# Loop through the packages
while IFS=" " read -r -a package; do

  # shellcheck disable=SC2128
  PACKAGE_PATH=$(basename "$package")

  # Calculate current and previous package paths / names
  PREV="./base/$PACKAGE_PATH"
  CURRENT="./pr/$PACKAGE_PATH"

  # Temporarily skipping these packages as they don't have any exposed static typing
  SKIP_PACKAGE_FOUND=0
  for skip_pkg in "${SKIP_PACKAGES[@]}"; do
    if [[ "$PACKAGE_PATH" == "$skip_pkg" ]]; then
      SKIP_PACKAGE_FOUND=1
      break
    fi
  done

  if [[ $SKIP_PACKAGE_FOUND -eq 1 ]]; then
    continue
  fi

  # Skip packages that are marked as private in their package.json (private: true)
  if [[ $(jq -r '.private' "./packages/$PACKAGE_PATH/package.json") == "true" ]]; then
    continue
  fi

  # Skip packages that don't exist in the base (packages introduced in PR).
  # Yarn's --out includes @ in the tarball name; pnpm's pack does not.
  BASE_TARBALL=$(find ./base -maxdepth 1 -type f \( -name "@${PACKAGE_PATH}-[0-9]*.tgz" -o -name "${PACKAGE_PATH}-[0-9]*.tgz" -o -name "@${PACKAGE_PATH}.tgz" \) -print -quit)
  if [[ -z "$BASE_TARBALL" ]]; then
    continue
  fi
  CURRENT_TARBALL=$(find ./pr -maxdepth 1 -type f \( -name "@${PACKAGE_PATH}-[0-9]*.tgz" -o -name "${PACKAGE_PATH}-[0-9]*.tgz" -o -name "@${PACKAGE_PATH}.tgz" \) -print -quit)
  if [[ -z "$CURRENT_TARBALL" ]]; then
    echo "Missing PR tarball for ${PACKAGE_PATH}" >&2
    exit 1
  fi

  # Extract the packed npm tarballs for the type comparison.
  mkdir "$PREV"
  tar -xf "$BASE_TARBALL" --strip-components=1 -C "$PREV"
  mkdir "$CURRENT"
  tar -xf "$CURRENT_TARBALL" --strip-components=1 -C "$CURRENT"

  # The base decides how the package is compared, so that an entry point the pull request removes is reported, and
  # one it adds is an addition. A package with a root type entry point is compared as a whole.
  if has_root_types "$PREV"; then
    if has_root_types "$CURRENT"; then
      compare_types "$PACKAGE_PATH" "$PREV" "$CURRENT"
    else
      echo "$PACKAGE_PATH: the root type entry point was removed" >&2
      record_breaking "$PACKAGE_PATH" "The root type entry point (types, typings or index.d.ts) was removed."
    fi
    continue
  fi

  # A package with only subpath exports, such as @grafana/plugin-compat, is compared one subpath at a time.
  PREV_SUBPATHS=$(subpath_types "$PREV/package.json")
  if [[ -z "$PREV_SUBPATHS" ]]; then
    compare_types "$PACKAGE_PATH" "$PREV" "$CURRENT"
    continue
  fi

  CURRENT_SUBPATHS=$(subpath_types "$CURRENT/package.json")
  while IFS=$'\t' read -r subpath prev_types; do
    label="${PACKAGE_PATH}${subpath#.}"
    current_types=$(awk -F '\t' -v key="$subpath" '$1 == key { print $2 }' <<<"$CURRENT_SUBPATHS")

    if [[ -z "$current_types" || ! -f "$CURRENT/$current_types" ]]; then
      echo "$label: the subpath export or its type definition file was removed" >&2
      record_breaking "$label" "The subpath export or its type definition file was removed."
      continue
    fi

    compare_types "$label" "$PREV/$prev_types" "$CURRENT/$current_types"
  done <<<"$PREV_SUBPATHS"

done <<<"$PACKAGES"

# "Export" the message to an environment variable that can be used across Github Actions steps
echo "is_breaking=$EXIT_CODE" >>"$GITHUB_OUTPUT"
echo "message=$GITHUB_MESSAGE" >>"$GITHUB_OUTPUT"
mkdir -p ./levitate
echo "$GITHUB_LEVITATE_MARKDOWN" >./levitate/levitate.md

if [[ "$IS_FORK" == "true" ]]; then
  cat ./levitate/levitate.md >> "$GITHUB_STEP_SUMMARY"
  exit $EXIT_CODE
fi

# We will exit the workflow accordingly at another step
exit 0
