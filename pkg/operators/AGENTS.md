# AGENTS.md — Operators

How to build an operator in `pkg/operators`. Read [`README.md`](README.md) first for how operators are hosted, standalone or in-process.

## The operator shape

Declare one exported `runner.Operator` value per operator, in its own package under `pkg/operators/<name>/`:

```go
var Operator = runner.Operator{
	Name:        "my-controller",           // GF_OPERATOR_NAME and the service name
	Description: "What it reconciles",
	Logger:      "my-controller",           // optional, defaults to Name
	Defaults:    runner.Options{Workers: 1, Resync: time.Minute, DrainTimeout: 30 * time.Second},
	NoNATS:      false,                     // true if the operator never reads rt.Subscriber
	Build:       build,
}
```

- `NoNATS: true` leaves `rt.Subscriber` nil on either host, so a standalone host neither dials NATS nor registers its metrics. Set it when the operator consumes no NATS deltas.
- `RequireExternalNATS: true` makes a standalone operator fail at startup when `[nats]` is enabled but unusable. Leave it off unless the operator cannot work on re-lists alone.

## Build and Run

`Build(rt *runner.Runtime) (*runner.Parts, error)` runs before any service starts. Only read configuration and construct things there: clients, controllers, informers. Don't start goroutines, dial connections that need cleanup, or block. Return configuration errors from `Build` so the operator fails at startup.

`Parts` holds what runs:

- `Services`: `dskit` services started in order after the host's own services and stopped in reverse order. If one fails, the operator's context is cancelled and `runner.Run` returns that failure.
- `Run(ctx, ready)`: runs the controllers until `ctx` is done. Call `ready()` once the controllers serve. Release anything opened here with `defer`.
- `ShutdownTimeout`: bounds how long `Run` may take to return after `ctx` is done. Zero waits forever.

Most controllers end `Run` with `runner.SyncThenRun`: start the informers first, then

```go
return runner.SyncThenRun(ctx, ready, func(ctx context.Context) {
	controller.Run(ctx, rt.Options.Workers)
}, registration.HasSynced)
```

It waits for the caches to sync, calls `ready`, then runs the controller. If `ctx` ends first, it returns the context's cause and never reports ready. `pkg/operators/folder/controller.go` is a complete example.

## Clients and Options

- `rt.Clients` is the `runner.Clients` interface. Get every apiserver client from it: `RESTConfig(serverURLKey, audience)` or `RESTClient(serverURLKey, audience)`. Always pass the real `[operator]` key (`<group>_server_url`) and the API group as the audience, so `Build` works on both hosts.
- Never build TLS settings or a token exchange client yourself, and never read `[operator]` server URLs or `[grpc_client_authentication]` directly for apiserver access. In-process, `rt.Clients` serves the loopback config and ignores those keys.
- When the operator really needs TLS settings or token exchange (for example a direct unified storage connection), get them through `runner.Remote(rt.Clients)`. It returns `runner.ErrNotRemote` in-process, which makes the operator standalone-only; return that error from `Build`.
- Read `rt.Options` (`Workers`, `Resync`, `DrainTimeout`) instead of parsing the shared `[operator]` keys. Standalone resolves them from `[operator]`; in-process uses `Defaults` as is. Operator-specific keys go under `[operator]` with `rt.Cfg.SectionWithEnvOverrides("operator")`; document them in the operator's README.
- `rt.Subscriber` may be nil. Check `nats.Enabled(rt.Subscriber)` and fall back to an apiserver watch or informer.
- `rt.Logger`, `rt.Registerer` and `rt.Tracer` are never nil inside `Build`. Register metrics on `rt.Registerer`, not the global registry, because in-process operators share a process with the server.

## Register the operator

- **Standalone**: add `standalone.Register(<name>.Operator)` to `pkg/operators/register.go`. `pkg/cmd/grafana` imports that package for its `init`.
- **In-process**: follow the provisioning services, for example `ProvideJobCleanupService` in `pkg/registry/apis/provisioning/job_cleanup.go`. A Wire provider wraps the operator in a named type with `inprocess.New(op, cfg, registerer, awaitStart, inprocess.Options{...})`. Pass the server's `cfg` and registerer. `awaitStart` must wait for the loopback config of the API the operator uses (provisioning uses `APIBuilder.awaitLoopbackConfig`, the post-start hook's unrouted config); it runs when the service starts, never inside a provider. Set `Options.Disabled` from configuration, and leave `Options.Subscriber` unset if the operator must not use NATS. Register the provider in `pkg/registry/apis/wireset.go`, add the type to `ProvideOperators` in `pkg/registry/operators`, and run `make gen-go`.
- A background service that is not an operator (for example provisioning's bootstrap or usage stats) goes in `pkg/registry/backgroundsvcs`, not in `ProvideOperators`.

## Tests

- Test `Build` against a `runner.Runtime` you construct: `setting.NewCfg()` with the keys set, `runner.NewClients(cfg)` for standalone or `runner.NewLoopbackClients(&rest.Config{...})` for in-process.
- To exercise the in-process lifecycle, run the operator through `inprocess.New` with an `awaitStart` that returns a test config. `pkg/operators/inprocess/inprocess_test.go` and `pkg/registry/apis/provisioning/inprocess_service_test.go` show the pattern.
- When you add an in-process operator, extend the `ProvideOperators` test in `pkg/registry/operators`.
- Cover the cases hosts differ on: NATS disabled (`rt.Subscriber == nil`), loopback clients, and `ctx` cancelled before the caches sync.
- Use `testing/synctest` instead of sleeps for anything time-based.

## Gotchas

- **Import cycles**: `runner`, `inprocess`, `supervision` and operator packages must not import `pkg/server`. The server has to import them to host operators in-process. Only `standalone` and `register.go` import `pkg/server`.
- **Wire**: changes to providers or the background service registry need `make gen-go`. Never block on the loopback config in a provider; Grafana hangs at startup.
- **enterprise_imports**: `pkg/extensions/enterprise_imports.go` lists OSS packages Grafana Enterprise imports and is generated. Don't edit it by hand. If you rename or move a package listed there (`pkg/operators/provisioning`, `runner`, `standalone`, `pkg/registry/operators`), the Enterprise build breaks; keep the import path or coordinate the change and regenerate it with `make generate-enterprise-imports` from a checkout with Enterprise.
- **Shared process**: in-process, the operator shares the global OpenTelemetry provider, Prometheus registry and logger with the server. Don't replace globals or call `os.Exit`.
- **Cancellation**: return `ctx` errors from `Run` as they are. `runner.Run` turns a cancellation caused by a failed service into that failure, so don't wrap or swallow it.
