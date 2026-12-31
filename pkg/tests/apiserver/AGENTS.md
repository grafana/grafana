# Migrating API integration tests

Use this guide when migrating tests under [pkg/tests/apis](../apis) or changing
the shared harness in this directory. The harness runs Grafana's production HTTP
routes and API server in process. Each environment owns a test database shared
by legacy and unified storage. The database uses the build edition's migrations.

## Migrate a suite in place

1. Read the existing setup and run the cases you plan to migrate. Identify the
   routes, API versions, feature flags, storage modes, roles, and permissions the
   cases cover. Keep full Grafana for cases that exercise application startup,
   plugin loading, or other wiring outside the harness.
2. Keep the files, test names, table cases, fixtures, and assertions where they
   are. Replace setup and client calls with the shared harness in
   `github.com/grafana/grafana/pkg/tests/apiserver`. Remove dependencies on
   `pkg/tests/apis` from the migrated cases. For SQL matrix tests, keep the
   `TestIntegration` prefix and `testutil.SkipIntegrationTestInShortMode(t)`.
3. Use `apiserver.Run(m)` in the package's single `TestMain` to manage the test
   database and feature provider. In a mixed package, keep full-server cases
   serial. The shared `testinfra` launcher restores the suite provider when
   Grafana stops.
4. Create the environment with `apiserver.New(t, apiserver.Options{...})`.
   Set per-instance flags with `FeatureFlags` and storage modes or other config
   with `Configure`. Use `cfg.UnifiedStorage` to select a dual-write mode for a
   resource. In `Register`, construct fresh production API builders or app
   installers and pass them to `env.Registrar`. Legacy HTTP routes come from
   the production `HTTPServer` constructor.
5. Use persisted user and permission fixtures. Preserve allowed and denied
   requests, cross-org cases, and every supported storage mode covered by the
   original suite. Scope mutable fixtures to each environment.
6. Add `t.Parallel()` to independent cases. Give cases that mutate the same
   records or run in different modes their own environments before
   parallelizing. Wait for an observable condition when indexing or background
   work is asynchronous.

## Use the existing helpers

| Need | Harness API |
| --- | --- |
| Admin, editor, viewer, and no-role users | `env.CreateOrgUsers(t, apiserver.OrgUsersArgs{...})`. The default is the main org. Set `GrafanaAdmin` only where the original fixture had server-wide privileges. |
| Core app routing | Preserve the suite’s routing and manifest flags. The harness runs the production token exchange on a loopback listener when `featuremgmt.FlagRouterRegisterCoreAPIs` is enabled. Use `env.WaitForRouterGroup(t, admin, group, router.SourceCore)` to verify that requests reach the core app. |
| Provisioning jobs | `common.NewInProcess` under `pkg/tests/apis/provisioning` registers both production API versions and starts the real operators. `common.InProcessGitEnv` shares the Git container while giving each case its own API and database. |
| A second organization | `env.Organizations.CreateWithMember`, then `CreateOrgUsers` with its `OrgID`. `GetOrCreate` follows auto-assignment policy and can return the main org. |
| A specific user or scoped grant | `env.CreateUser` and `env.SetPermissions`. |
| Service-account authentication | Use the token from Grafana’s service-account API in `apiserver.User{BearerToken: token}`. Pass an explicit namespace to `GetResourceClient`. |
| Generated SDK clients | `env.ClientRegistry(caller)`. |
| Kubernetes REST client | `env.RESTClient(t, caller, &groupVersion)`. |
| Legacy HTTP clients | `env.HTTPClient(t, caller)` provides the client and base URL. |
| IAM and Zanzana | Use `apiserver.WithZanzana` to configure the embedded authorizer and reconciliation mode. Register the production IAM API with `env.RegisterIAM(t)`. After permission changes, use `env.AwaitZanzanaReconcile(t, admin)` to wait for the reconciler. |
| Runtime feature toggles | Use `env.SetFeatureFlag(t, flag, enabled)` for future requests to this environment. Startup settings are resolved when `New` runs. |
| Restarting an API server | Call `env.Stop()` and pass `env.DB` as `Options.Database` to the next server. The original test owns the database and its cleanup. |
| Kubernetes resource operations | `env.GetResourceClient(t, apiserver.ResourceClientArgs{User: caller, GVR: gvr})`. An omitted namespace uses the caller's namespace. |
| List or raw HTTP | `env.List(t, caller, namespace, gvr)` or `apiserver.DoRequest(t, env, params, result)`. |
| Fixture data and discovery | `apiserver.LoadYAMLOrJSONFile`, `apiserver.SanitizeJSON`, and `env.GroupVersionInfoJSON`. |
| Direct service calls | Use `env.Context(ctx)` to carry the environment's feature flags. Set `cfg.EnableSearch` in `Configure` for APIs that need the production search index. |

Use `env.ClientConfig(caller)` for typed clients. Requests go through production
credential verification, user and permission synchronization, and storage
authorization. Keep those paths intact when migrating permission tests.

## Keep the harness shared

- Put API-specific registration and fixtures in the suite. Reuse production
  constructors, Wire sets, and authentication registration when a migration
  needs more dependencies. Regenerate Wire with `make gen-go` after changing
  the injector, and regenerate the matched Enterprise Wire graph in
  `grafana-enterprise`.
- Let `db.NewTestStore` own database selection and cleanup through
  `GRAFANA_TEST_DB`. Avoid shared truncation, process environment changes, and
  global feature-provider changes in parallel cases.
- The harness waits for `/readyz` and drains requests and watches before
  database cleanup. The production unified storage client has no shutdown
  method, so storage workers can outlive the test database.

## Validate the migration

Run the same cases before and after migration. Compare results, case counts,
and existing skips. When measuring a migration, use uncached runs with the same
settings and compare package test time separately from compilation. Keep timing
assertions out of correctness tests.

Run the migrated package with shuffle and the race detector, then run all three
databases. Replace the package below with the one you migrated.

```sh
pkg=./pkg/tests/apis/playlist
GRAFANA_TEST_DB=sqlite3 go test -race "$pkg" -shuffle=on -count=3 -timeout=10m
for backend in sqlite3 mysql postgres; do
    GRAFANA_TEST_DB="$backend" go test "$pkg" -count=1 -timeout=10m || exit 1
done
```

MySQL and PostgreSQL use the repository's `MYSQL_*` and `POSTGRES_*` test
connection settings. See the
[backend integration test guide](../../../contribute/backend/style-guide.md#integration-tests)
for CI conventions. If you change the harness, also run `./pkg/tests/apiserver`
with the matrix and race detector to cover isolation, permissions, feature flags,
and watch shutdown.

## Examples

- [Playlist](../apis/playlist/playlist_test.go) registers a production app
  installer and retains a full-server test for plugin routing.
- [Short URL](../apis/shorturl/shorturl_test.go) migrates cases inside an existing
  test while preserving full-server coverage for legacy visibility.
- [IAM user](../apis/iam/user/user_test.go) registers the production IAM builder
  and creates real users in separate organizations. Its existing permission
  assertions exercise caller identity through unified storage.
