# Cross-version compatibility tests

Two Grafana versions can run against the same storage at the same time, for example during a rolling deployment or after a rollback.
The tests in this directory check that data written by one version survives being read and rewritten by the other.

Each package has three tests, run as separate phases on one database:

- `TestCompatSetup` runs on version A and creates the fixtures.
- `TestCompatUpdate` runs on version B: it reads the fixtures and rewrites them.
- `TestCompatVerify` runs on version A again: it checks that its data survived B's rewrite, then deletes everything.

CI runs two round trips, each on a fresh database:

1. Older, newer, older: an upgrade followed by a rollback.
2. Newer, older, newer: a rollback followed by a re-upgrade.

In CI, `.github/workflows/pr-test-compat.yml` (with `run-compat-tests.yml`) runs this commit against the newest release of the previous minor, starting with 13.4.
Until the first eligible 13.4 tag exists, CI uses the `release-13.4.0` branch for the initial baseline.
For later release cycles without an eligible tag, CI runs this commit against itself.
It runs the Enterprise build (`-tags=enterprise`) for internal pull requests and `main`, and the OSS build for pull requests from forks, which cannot clone grafana-enterprise.
For Enterprise, this commit pairs with the grafana-enterprise branch of the same name, or main, and the older version uses the matching release branch or tag.
CI only selects a stable Enterprise baseline tag once both repositories have published it.
Each version runs the tests it ships with, so a change here reaches the older side only through a release that contains it.
A package only the newer version ships runs against the newer version alone, on its own database, until a release that contains it is the older version.
The job summary lists the commits that were tested and whether the run was really cross-version.
When a phase fails, the job uploads the test logs, the manifests the phases hand to each other, and the SQLite databases as the `compat-<edition>` artifact, kept for 7 days.

## Smoke tests: every resource, no code needed

`smoke/` discovers every namespaced `*.grafana.app` resource with create, get, list, update, and delete, and checks one object per resource:

- Setup creates it.
- Update reads it in every version B serves, then updates and patches it in B's preferred version; stale writes must be rejected.
- Verify reads it in every version A serves, checks that A's values and B's metadata survived, then deletes it and checks it is gone.

Reads also fail when the server reports a failed conversion in `status.conversion`.
The newer version must keep serving every resource and API version the older one wrote.

By default the object is `{"spec": {}}`.
If your resource needs more, the test fails on the PR that adds it and asks for one of these:

- a fixture in `smoke/testdata/<group>/<resource>.yaml`, in any served version; annotate it with `compat.grafana.app/server-named: "true"` if the server derives the name, or
- an entry in `smoke/skip.yaml`, which also covers feature flags, legacy storage, and stale writes; its header explains each section.

A failing smoke test logs the owners of the fixtures in `smoke/testdata/<group>/` when that directory has its own CODEOWNERS entry.
Without one, failures go to the owners of `apps/<app>/`, or of `pkg/apps/<app>/` or `pkg/registry/<app>/` in grafana-enterprise for an Enterprise app, else to the owners of this directory.

Each version follows its own `skip.yaml`, and stale entries fail the test, so the list shrinks as resources move on.

## Deep tests: one package per resource

The smoke test cannot check field values or behavior across several objects.
For that, add a package next to `folders/` and give it a CODEOWNERS entry.
`folders/` builds a small tree, has the other version move folders through both the k8s and the legacy API, and checks nesting in every served version, the `parents`, `children` (with paging), `counts`, `access`, and `status` subresources, folder permissions, list pagination and label selectors, and deleting a non-empty subtree.
`dashboards/` checks that history, rollback, trash, and restore preserve dashboard content across builds, including classic v1, v2, and v1 dashboards edited through v2.
`unifiedstorage/` checks dashboard and folder search, search-backed lists, and paginated list-keys. It checks on-disk Bleve index handoff on upgrade and searches freshly built indexes on rollback. Bleve backend tests exercise the feature combinations that require a rebuild.
`gitsync/` checks that a local Git Sync repository, a queued pull job, its archive, and the dashboard it provisioned survive the other version.
If a local run stops before Verify, remove the directory named in `git-repository-path` in the data directory.
`iam/` checks that users, teams, service accounts, and, in Enterprise, custom roles survive an update by the other version, and that a team's folder grant, inherited by a nested folder and dashboard, still gives its members access after the other version changes it.
Keep deep-test assertions focused on data and operations that must survive a handoff between builds. Use single-version integration and unit tests for detailed API responses, conversion rules, and editor behavior.
Copy it as a starting point.
The package needs:

- a `TestMain` that calls `compat.Main(m)`,
- `TestCompatSetup`, `TestCompatUpdate`, and `TestCompatVerify`, each starting Grafana with `compat.NewHelper(t)`,
- `compat.Served(t, h)` to find the versions the running server serves.

Keep Testcontainers out of compat binaries, even through indirect imports: its package initializer probes other processes before `TestMain`, which triggers the CI runner’s security policy. For local provisioning tests, use `pkg/tests/apis/provisioning/fixture` rather than the Git-server helpers in `provisioning/common`.

Fixture names and values are a contract with older versions, because those versions keep verifying them as they were written.
Only add fixtures.
Change or remove a fixture only together with the older versions that check it.

The Scopes suite requires a fixture or a documented waiver for every namespaced Scopes CRUD resource it discovers.
For a temporary waiver, record why the suite cannot cover the resource and add a TODO beside the entry describing the coverage to add.

## Running locally

Check out the older version next to this one, then run the phases the workflow runs, for the packages both checkouts can build.
For the upgrade-then-rollback round trip:

```bash
(
set -eo pipefail
git worktree add ../grafana-old <older-ref>
compat_packages() { go list ./pkg/tests/compat/... | grep '/pkg/tests/compat/' | LC_ALL=C sort; }
newer=$(compat_packages)
older=$(cd ../grafana-old && compat_packages)
shared=$(LC_ALL=C comm -12 <(printf '%s\n' "$newer") <(printf '%s\n' "$older"))
if [ -z "$shared" ]; then
  echo "No buildable compatibility suites in common" >&2
  exit 1
fi
pkgs=()
while IFS= read -r pkg; do pkgs+=("$pkg"); done <<< "$shared"
export GRAFANA_COMPAT_DIR=$(mktemp -d)/upgrade-rollback
(cd ../grafana-old && GRAFANA_COMPAT_ROLE=older go test -count=1 -run '^TestCompatSetup$' "${pkgs[@]}")
GRAFANA_COMPAT_ROLE=newer go test -count=1 -run '^TestCompatUpdate$' "${pkgs[@]}"
(cd ../grafana-old && GRAFANA_COMPAT_ROLE=older go test -count=1 -run '^TestCompatVerify$' "${pkgs[@]}")
)
```

For rollback then re-upgrade, swap the directories.
For Enterprise, overlay grafana-enterprise onto both checkouts with its `build.sh` and export `GOFLAGS=-tags=enterprise` and `GRAFANA_TEST_EDITION=enterprise` before listing packages and running the phases.

Smoke resource assertion failures log their owners from CODEOWNERS and add a resource entry to the GitHub Actions job summary.
For every failed phase, including a crash or timeout, the phase runner adds a package-owner entry with the version role and round trip. A crash can leave only the package entry.
Update and Verify change and delete the data, so each round trip needs a new `GRAFANA_COMPAT_DIR`.
Set `GRAFANA_COMPAT_SAME_BUILD=1` when running all phases with the same binary. CI sets this automatically.
Without `GRAFANA_COMPAT_DIR` every test skips, so these tests never run as part of the unit or integration suites.
Only SQLite is supported for now.

### Testing a SQL-to-KV switch

The harness defaults to SQL-backed KV. Set `GF_UNIFIED_STORAGE_ENABLE_SQLKV_BACKEND=false` to use legacy SQL.
From the newer checkout, use the older worktree above to run **older SQL → newer KV → older KV** on the same test databases.

```bash
(
set -e
old_checkout=../grafana-old
export GRAFANA_COMPAT_DIR="$(mktemp -d)/sql-to-kv"
(cd "$old_checkout" && GF_UNIFIED_STORAGE_ENABLE_SQLKV_BACKEND=false GRAFANA_COMPAT_ROLE=older \
  go test -count=1 -run '^TestCompatSetup$' ./pkg/tests/compat/{smoke,folders})
GF_UNIFIED_STORAGE_ENABLE_SQLKV_BACKEND=true GRAFANA_COMPAT_ROLE=newer \
  go test -count=1 -run '^TestCompatUpdate$' ./pkg/tests/compat/{smoke,folders}
(cd "$old_checkout" && GF_UNIFIED_STORAGE_ENABLE_SQLKV_BACKEND=true GRAFANA_COMPAT_ROLE=older \
  go test -count=1 -run '^TestCompatVerify$' ./pkg/tests/compat/{smoke,folders})
)
```

Set `old_checkout=.` to try this on one build. Verify fails if you switch back to legacy SQL after KV writes because legacy SQL reads stale rows.
