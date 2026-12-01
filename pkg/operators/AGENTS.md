# AGENTS.md — Operators

How to build an operator in `pkg/operators`. Read [`README.md`](README.md) first to see how operators run, standalone or in-process.

## The operator shape

Each operator lives in its own package, `pkg/operators/<name>/`, and exports one `runner.Operator`:

```go
var Operator = runner.Operator{
	Name:        "my-controller", // GF_OPERATOR_NAME and the service name
	Description: "What it reconciles",
	Defaults:    runner.Options{Workers: 1, Resync: time.Minute, DrainTimeout: 30 * time.Second},
	NoNATS:      false, // true if the operator never reads rt.Subscriber
	Build:       build,
}
```

- Set `NoNATS: true` if the operator doesn't use NATS. `rt.Subscriber` is then always nil.
- Set `RequireExternalNATS: true` only if a standalone operator can't work without NATS.
- If the server must hand the operator its own services, export a constructor that takes options, as `provisioning.NewRepoOperator(opts ...Option)` does. Keep the exported standalone value option-free.

## Build and Run

`Build(rt *runner.Runtime) (*runner.Parts, error)` runs before anything starts. Only read settings and create clients, informers and controllers there. Don't start goroutines or block. Return config errors from `Build` so the operator fails at startup.

`Parts` holds what runs:

- `Services`: started in order and stopped in reverse order. If one fails, the operator stops with that error.
- `Run(ctx, ready)`: runs the controllers until `ctx` is done. Call `ready()` once they serve. Wait for every goroutine you start before returning: in-process, the server may stop the apiserver as soon as `Run` returns.
- `ShutdownTimeout`: how long a standalone operator waits for `Run` to return after `ctx` is done. Zero means no limit. In-process hosts ignore it and always wait.

Most controllers end `Run` with `runner.SyncThenRun`. It waits for the informer caches to sync, calls `ready`, then runs the controller:

```go
return runner.SyncThenRun(ctx, ready, func(ctx context.Context) {
	controller.Run(ctx, rt.Options.Workers)
}, registration.HasSynced)
```

`pkg/operators/folder/controller.go` is a complete example.

## Clients and Options

- `rt.Clients` has one method: `RESTConfig(serverURLKey, audience)`. Pass the `[operator]` key for the API group (`<group>_server_url`) and the group as the audience. For an untyped client, use `runner.RESTClient(rt.Clients, serverURLKey, audience)`.
- Don't build TLS settings or token exchange yourself, and don't read `[operator]` URLs or `[grpc_client_authentication]` directly. In-process, `rt.Clients` returns the loopback config and those keys don't apply.
- If the operator really needs TLS or token exchange, call `runner.Remote(rt.Clients)`. It returns `runner.ErrNotRemote` in-process, so the operator becomes standalone-only.
- Read `rt.Options` (`Workers`, `Resync`, `DrainTimeout`) instead of parsing settings. Standalone fills them from `[operator]`; in-process fills them from `inprocess.Options.Settings`, falling back to `Defaults`.
- Put operator-specific settings in a struct with a getter that returns the value the host passed in, or reads `[operator]` otherwise. See `RepositorySettings` and `WithRepositorySettings` in `provisioning/settings.go`.
- `rt.Subscriber` can be nil. Check `nats.Enabled(rt.Subscriber)` and fall back to a watch or informer.
- Register metrics on `rt.Registerer`, never the global registry. In-process, the operator shares the server's registry.

## Register the operator

- **Standalone**: add `standalone.Register(<name>.Operator)` to `pkg/operators/register.go`.
- **In-process**: put the host next to the operator, as `pkg/operators/provisioning/inprocess.go` does:
  - Write a Wire provider that returns a named type wrapping `inprocess.New(op, cfg, registerer, awaitStart, inprocess.Options{...})`. If several operators share the same server services, have Wire build them once, as `ProvideServerHost` does.
  - Pass the server's services as options, and settings from the feature's own config section as `inprocess.Options.Settings` and typed options.
  - `awaitStart` must wait for the loopback config of the API the operator uses. It runs when the service starts, never inside the provider.
  - Set `Options.Disabled` from config.
  - Register the provider in `pkg/registry/apis/wireset.go`, add the type to `ProvideOperators` in `pkg/registry/operators`, then run `make gen-go`.
- A background service that isn't an operator, such as provisioning's bootstrap, goes in `pkg/registry/backgroundsvcs`, not in `ProvideOperators`.

## Tests

- Test `Build` with a `runner.Runtime` you build yourself: `setting.NewCfg()` with your keys, plus `runner.NewClients(cfg)` for standalone or `runner.NewLoopbackClients(&rest.Config{...})` for in-process.
- Test the in-process host by running the operator through it on a loopback config against a fake API. See `provisioning/inprocess_host_test.go`.
- Cover what differs between hosts: no NATS, loopback clients, host-supplied options and settings, and `ctx` cancelled before the caches sync.
- Extend the `ProvideOperators` test when you add an in-process operator.
- Use `testing/synctest` instead of sleeps.

## Gotchas

- **Import cycles**: `runner`, `inprocess`, `supervision` and operator packages must not import `pkg/server`. Only `standalone` and `register.go` do. Put tests that run an operator through `standalone` in an external `_test` package, as `provisioning/standalone_test.go` does. Otherwise the Enterprise Wire build hits an import cycle.
- **Wire**: run `make gen-go` after changing providers. The Enterprise Wire output must be regenerated in Grafana Enterprise too, and merged together with the OSS change. Never wait for the loopback config inside a provider, or Grafana hangs at startup.
- **Enterprise hooks**: `provisioning.RegisterRunnerOptions` hooks apply only to the exported standalone definitions, not to in-process operators.
- **enterprise_imports**: `pkg/extensions/enterprise_imports.go` lists OSS packages that Enterprise imports, such as `pkg/operators/provisioning`, `runner`, `standalone` and `pkg/registry/operators`. It's generated, so don't edit it by hand. Renaming or moving one of these packages breaks the Enterprise build.
- **Shared process**: in-process, the operator shares the server's tracer, metrics registry and logger. Don't replace globals or call `os.Exit`.
- **Cancellation**: return `ctx` errors from `Run` unchanged. `runner.Run` relies on them to report which service failed.
