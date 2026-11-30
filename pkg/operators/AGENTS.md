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

- `NoNATS: true` leaves `rt.Subscriber` nil so the host neither dials NATS nor registers its metrics. Set it when the operator consumes no NATS deltas.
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

- Get every apiserver client from `rt.Clients`: `RESTConfig(serverURLKey, audience)` or `RESTClient(serverURLKey, audience)`. Use one `[operator]` key per API group (`<group>_server_url`) and the API group as the audience.
- Never build TLS settings or a token exchange client yourself, and never read `[operator]` server URLs or `[grpc_client_authentication]` directly for apiserver access. In-process, `rt.Clients` serves the loopback config and ignores those keys; reading them directly breaks the in-process host.
- `rt.Clients.TokenExchangeClient()` returns `runner.ErrNoTokenExchange` in-process. Don't call it on the in-process path; take the dependency from the server instead (see Server services under Register the operator). `rt.Clients.Loopback()` reports which host you are on.
- Read `rt.Options` (`Workers`, `Resync`, `DrainTimeout`) for the shared `[operator]` keys instead of parsing them. Operator-specific keys go under `[operator]` with `rt.Cfg.SectionWithEnvOverrides("operator")`; document them in the operator's README.
- `rt.Subscriber` may be nil. Check `nats.Enabled(rt.Subscriber)` and fall back to an apiserver watch or informer.
- `rt.Logger`, `rt.Registerer` and `rt.Tracer` are never nil inside `Build`. Register metrics on `rt.Registerer`, not the global registry, because in-process operators share a process with the server.

## Register the operator

- **Standalone**: add `standalone.Register(<name>.Operator)` to `pkg/operators/register.go`. `pkg/cmd/grafana` imports that package for its `init`.
- **In-process**: follow `pkg/operators/folder/inprocess.go`. A Wire provider wraps the operator with `inprocess.New(op, inprocess.Deps{...})` in a named type, the provider goes in `pkg/registry/apis/wireset.go` and the type in `pkg/registry/backgroundsvcs/background_services.go`. Pass `AwaitLoopback: restConfig.GetRestConfig` (an `apiserver.RestConfigProvider`); it runs when the service starts, never inside a provider. Set `Disabled` from configuration so the in-process and standalone copies don't both run. Run `make gen-go` afterwards.
- **Server services**: when the operator needs something the loopback config can't give, such as unified storage search, take it as an optional field (see `folder.Server` and `folder.NewOperator`) that the in-process provider sets and the standalone `Operator` value leaves nil.

## Tests

- Test `Build` against a `runner.Runtime` you construct: `setting.NewCfg()` with the keys set, `runner.NewClients(cfg)` for standalone or `runner.NewLoopbackClients(cfg, &rest.Config{...})` for in-process.
- To exercise the whole lifecycle, run the operator through `inprocess.New` against an `httptest.Server` posing as the apiserver. `pkg/operators/inprocess/provisioning_test.go` does this for the provisioning jobs operator.
- Cover the cases hosts differ on: NATS disabled (`rt.Subscriber == nil`), loopback clients, and `ctx` cancelled before the caches sync.
- Use `testing/synctest` instead of sleeps for anything time-based.

## Gotchas

- **Import cycles**: `runner`, `inprocess`, `supervision` and operator packages must not import `pkg/server`. The server has to import them to host operators in-process. Only `standalone` and `register.go` import `pkg/server`.
- **Wire**: changes to providers or the background service registry need `make gen-go`. Never block on the loopback config in a provider; Grafana hangs at startup.
- **enterprise_imports**: `pkg/extensions/enterprise_imports.go` lists OSS packages Grafana Enterprise imports and is generated. Don't edit it by hand. If you rename or move a package listed there (`pkg/operators/folder`, `provisioning`, `runner`, `standalone`), the Enterprise build breaks; keep the import path or coordinate the change and regenerate it with `make generate-enterprise-imports` from a checkout with Enterprise.
- **Shared process**: in-process, the operator shares the global OpenTelemetry provider, Prometheus registry and logger with the server. Don't replace globals or call `os.Exit`.
- **Cancellation**: return `ctx` errors from `Run` as they are. `runner.Run` turns a cancellation caused by a failed service into that failure, so don't wrap or swallow it.
