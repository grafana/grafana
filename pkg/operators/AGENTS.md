# AGENTS.md — Operators

Rules for writing operators in `pkg/operators`. Read [`README.md`](README.md) first for the design and the steps to add an operator.

## Operator shape

One package per operator, `pkg/operators/<name>/`, exporting one `runner.Operator`:

```go
var Operator = runner.Operator{
	Name:        "my-controller", // GF_OPERATOR_NAME and the service name
	Description: "What it reconciles",
	Defaults:    runner.Options{Workers: 1, Resync: time.Minute, DrainTimeout: 30 * time.Second},
	Build:       build,
}
```

- Set `NoNATS: true` if the operator never uses NATS.
- Set `RequireExternalNATS: true` only if a standalone operator can't work without NATS.
- If the server must pass in its own services, export `New<Name>Operator(opts ...Option)` and build the exported standalone value without server-supplied options. It can still apply standalone registration hooks, as provisioning does with `withRegisteredRunnerOptions()`, so keep those.

## Build and Run

- `Build(rt)` only reads settings and creates clients, informers and controllers. No goroutines, no blocking. Return config errors from it.
- `Parts.Run(ctx, ready)` runs until `ctx` is done. Call `ready()` once the controllers serve. Wait for every goroutine you start before returning, because in-process the server may stop the apiserver right after.
- For a single informer-backed controller, end `Run` with `runner.SyncThenRun(ctx, ready, run, informer.HasSynced)`. It waits for the caches, calls `ready`, then runs the controller. See `folder/controller.go`. An operator with several controllers or goroutines must decide itself when to call `ready` and how to stop them, as the provisioning job queue and jobs operators do.
- `Parts.ShutdownTimeout` only applies standalone, and only limits the wait for `Run` to return after cancellation. Zero waits forever. The runner then stops the supervised services with no deadline, so deployments that need a bound on total shutdown must set their own.
- Return `ctx` errors from `Run` unchanged.

## Runtime

- Get apiserver configs only from `rt.Clients.RESTConfig(serverURLKey, audience)` or `runner.RESTClient(rt.Clients, serverURLKey, audience)`. Pass the real `[operator]` key and the API group as the audience.
- Never build TLS settings or token exchange yourself, or read `[operator]` URLs or `[grpc_client_authentication]` directly. If you truly need them, use `runner.Remote(rt.Clients)` only as the standalone fallback, and let the server inject the dependency in-process, as provisioning's `ResourceClients` does with `WithResourceClients`. Calling `runner.Remote` on the in-process path makes the operator standalone-only.
- Read `rt.Options` instead of parsing `worker_count`, `resync_interval` or `drain_timeout`.
- For operator-specific settings, use a struct with a getter that returns what the host passed, or reads `[operator]` otherwise. See `provisioning/settings.go`.
- `rt.Subscriber` can be nil. Check `nats.Enabled(rt.Subscriber)` and fall back to a watch.
- Register metrics on `rt.Registerer`, never the global registry.

## Tests

- Test `Build` with the `Clients` of each host the operator supports: `runner.NewClients(cfg)` for standalone, `runner.NewLoopbackClients(&rest.Config{...})` for in-process. If the operator supports both hosts, test the loopback path with the server's injected options. A standalone-only operator (one that needs `runner.Remote` in-process too) should test that `Build` fails with `runner.ErrNotRemote` on loopback clients.
- Run in-process operators through `inprocess.New` against a fake API. See `provisioning/inprocess_test.go`.
- Cover no NATS, host-supplied options and settings, and `ctx` cancelled before the caches sync.
- Extend the `ProvideOperators` test when you add an in-process operator.
- Use `testing/synctest` instead of sleeps.

## Gotchas

- **Import cycles**: only `standalone` and `register.go` may import `pkg/server`. Put tests that run an operator through `standalone` in an external `_test` package (see `provisioning/standalone_test.go`), or the Enterprise build hits a cycle.
- **Wire**: run `make gen-go` after changing providers. Enterprise has its own Wire output, so a provider change needs a paired `grafana-enterprise` PR. Never wait for the loopback config inside a provider; Grafana hangs at startup.
- **Enterprise provisioning types**: in-process operators get them from the API builder's Wire-built factories, passed in `ServerHost.options`. Standalone has no API builder, so `provisioning.RegisterRunnerOptions` hooks build them, and only the exported standalone values apply those hooks. A new Enterprise type needs both.
- **enterprise_imports**: `pkg/extensions/enterprise_imports.go` is generated. Don't edit it. Renaming or moving a package it lists, such as `pkg/operators/provisioning` or `pkg/registry/operators`, breaks Enterprise.
- **Shared process**: in-process, don't replace globals or call `os.Exit`.
- **Non-operators**: a background service that isn't an operator, such as provisioning bootstrap, goes in `pkg/registry/backgroundsvcs`, not `ProvideOperators`.
