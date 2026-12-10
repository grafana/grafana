#!/bin/bash

# Set default values for dist-tag and registry for local development
# to prevent running this script and accidentally publishing to npm
dist_tag="canary"
registry="http://localhost:4873"

# Require either ACTIONS_ID_TOKEN_REQUEST_URL or NPM_TOKEN to be set
if [ -z "$ACTIONS_ID_TOKEN_REQUEST_URL" ] && [ -z "$NPM_TOKEN" ]; then
    echo "ERROR: Either ACTIONS_ID_TOKEN_REQUEST_URL or NPM_TOKEN environment variable must be set."
    echo "If running in Github Actions, ensure that 'id-token: write' permission is granted."
    exit 1
fi

# Parse command line arguments
while [[ $# -gt 0 ]]; do
    key="$1"
    case $key in
        --dist-tag)
        dist_tag="$2"
        shift # past argument
        shift # past value
        ;;
        --registry)
        registry="$2"
        shift # past argument
        shift # past value
        ;;
        *)    # unknown option
        echo "Unknown option: $1"
        exit 1
        ;;
    esac
done

echo "Starting to release $dist_tag version with NPM version $(npm --version) to registry $registry"

if [ -n "$NPM_TOKEN" ]; then
  echo "Configured NPM_TOKEN in ~/.npmrc"
  registry_without_protocol=${registry#*:}
  echo "$registry_without_protocol/:_authToken=${NPM_TOKEN}" >> ~/.npmrc
fi

# Prints gt, lt or eq for two x.y.z versions. A prerelease suffix is ignored.
compare_versions() {
    local a b i
    IFS='.' read -r -a a <<< "${1%%-*}"
    IFS='.' read -r -a b <<< "${2%%-*}"
    for i in 0 1 2; do
        if (( 10#${a[i]:-0} > 10#${b[i]:-0} )); then echo gt; return; fi
        if (( 10#${a[i]:-0} < 10#${b[i]:-0} )); then echo lt; return; fi
    done
    echo eq
}

# The "latest" tag is decided per package, because one run can publish packages from different release groups. An
# older Grafana release line still publishes @grafana/ui after it is released on its own, and a single run-wide
# "latest" would move that package back to the older version. A package that is not newer than its own "latest" on
# the registry is published under "v<major>.<minor>-latest" instead. Any other dist-tag is used as given.
# Prints the dist-tag, or fails if the registry cannot say what the package's "latest" is.
dist_tag_for() {
    local name="$1" version="$2" output latest error_code major minor

    if [[ "$dist_tag" != "latest" ]]; then
        echo "$dist_tag"
        return
    fi

    if output=$(npm view "$name" dist-tags.latest --json --silent --registry "$registry"); then
        latest=$(jq -r 'if type == "string" then . else empty end' <<<"$output" 2>/dev/null)
    else
        # E404 means the package has never been published, so this version becomes its first "latest".
        error_code=$(jq -r '.error.code // empty' <<<"$output" 2>/dev/null)
        if [[ "$error_code" != "E404" ]]; then
            echo "ERROR: Could not read the latest version of $name (${error_code:-no error code})." >&2
            return 1
        fi
    fi

    if [[ -z "$latest" || "$(compare_versions "$version" "$latest")" == "gt" ]]; then
        echo "latest"
        return
    fi

    IFS='.' read -r major minor _ <<< "$version"
    echo "Publishing $name@$version under v${major}.${minor}-latest: it is not newer than its latest, $latest." >&2
    echo "v${major}.${minor}-latest"
}

# Loop over .tar files in directory and publish them to npm registry.
# A version that is already published is skipped, so running the script again after a partial publish can end green.
failed_packages=()
for file in ./npm-artifacts/*.tgz; do
    if ! spec=$(tar -xzOf "$file" package/package.json | node -p 'const p = JSON.parse(require("fs").readFileSync(0, "utf8")); p.name + "@" + p.version'); then
        echo "ERROR: Could not read the name and version of $file"
        failed_packages+=("$file")
        continue
    fi

    if view_output=$(npm view "$spec" version --json --silent --registry "$registry"); then
        echo "Skipping $spec: it is already published."
        continue
    fi

    # Only E404 means that the version is not published. Any other error, such as a network failure, says nothing about it.
    error_code=$(jq -r '.error.code // empty' <<<"$view_output" 2>/dev/null)
    if [[ "$error_code" != "E404" ]]; then
        echo "ERROR: Could not check whether $spec is already published (${error_code:-no error code})."
        failed_packages+=("$file")
        continue
    fi

    if ! package_tag=$(dist_tag_for "${spec%@*}" "${spec##*@}"); then
        failed_packages+=("$file")
        continue
    fi

    if ! npm publish "$file" --tag "$package_tag" --registry "$registry"; then
        failed_packages+=("$file")
    fi
done

# Log failed packages and exit with error if any failed
if (( ${#failed_packages[@]} > 0 )); then
    echo ""
    echo "ERROR: The following packages failed to publish:"
    for pkg in "${failed_packages[@]}"; do
        echo "  - $pkg"
    done
    exit 1
fi

