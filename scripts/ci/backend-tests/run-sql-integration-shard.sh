#!/usr/bin/env bash
set -euo pipefail

sqlite=0
if [[ ${1:-} == --sqlite ]]; then
    sqlite=1
    shift
fi
shard=${1:?Usage: run-sql-integration-shard.sh [--sqlite] <shard> [enterprise checkout]}
enterprise_dir=${2:-}
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
discover="$script_dir/pkgs-with-tests-named.sh"

test_flags=(-timeout=12m)
if (( ! sqlite )); then
    lock_file=$(cd "${RUNNER_TEMP:-${TMPDIR:-/tmp}}" && mktemp "$PWD/grafana-sql-tests.XXXXXX")
    trap 'rm -f "$lock_file"' EXIT
    # Fall back to serial builds on systems without util-linux flock.
    test_flags+=(-p=1)
elif [[ -n "$enterprise_dir" ]]; then
    test_flags=(-timeout=16m)
fi

grafana_packages=$("$discover" -b TestIntegration -i)
enterprise_packages=""
build_tags=()
if [[ -n "$enterprise_dir" ]]; then
    build_tags=(-tags=enterprise)
    # Keep the SAML exclusion in sync with the Enterprise root-module job.
    enterprise_packages=$(cd "$enterprise_dir" &&
        "$discover" -b TestIntegration -i -d ./pkg/... |
        awk '$0 != "github.com/grafana/grafana-enterprise/pkg/saml"')
fi

# The two module runs share the same CI job, so their weights must be added together.
packages=$(printf '%s\n' "$grafana_packages" "$enterprise_packages" |
    "$script_dir/shard.sh" -N "$shard" -d - -w "$script_dir/sql-integration-weights.txt")
grafana_shard=()
enterprise_shard=()
while IFS= read -r package; do
    case "$package" in
        github.com/grafana/grafana-enterprise/*) enterprise_shard+=("$package") ;;
        ?*) grafana_shard+=("$package") ;;
    esac
done <<< "$packages"

run_tests() {
    if (( $# == 0 )); then
        echo "No packages in this shard for $PWD"
        return
    fi

    echo "Testing packages in $PWD"
    echo "Running tests now"
    if (( ! sqlite )) && flock -F "$lock_file" true 2>/dev/null; then
        # Build in parallel, but let only one test binary use the database at a time.
        # The outer watchdog covers lock waits. The binary gets its own 12-minute timeout.
        CGO_ENABLED=0 go test -vet=off "${build_tags[@]}" -p=4 \
            -exec "flock -F \"$lock_file\"" -timeout="$((12 * $# + 1))m" \
            -run '^TestIntegration' "$@" -args -test.timeout=12m
    else
        CGO_ENABLED=0 go test -vet=off "${build_tags[@]}" "${test_flags[@]}" -run '^TestIntegration' "$@"
    fi
}

run_tests "${grafana_shard[@]}"
if [[ -n "$enterprise_dir" ]]; then
    (cd "$enterprise_dir" && run_tests "${enterprise_shard[@]}")
fi
