# Operators

An operator is a set of controllers that watch Grafana resources through the apiserver and act on them, for example the folder cascade-delete controller in `folder/` or the provisioning operators in `provisioning/`.

Every operator is declared once, as a `runner.Operator`, and can then be hosted in one of two ways:

- **Standalone**: the operator runs as its own Grafana process (`target = operator`) and reaches the apiserver over the network.
- **In-process**: the operator runs as a background service inside the Grafana server, on the server's loopback apiserver config.

`runner.Run` is the same for both hosts. The host decides how the operator gets its apiserver clients, NATS subscriber, logger, metrics and health reporting. Today the standalone definitions in `folder/` and `provisioning/` run only standalone, and Grafana's provisioning controllers run in-process through their own `runner.Operator` wrappers in `pkg/registry/apis/provisioning`, until the two are unified.

## Packages

| Package        | What it does                                                                                                                  |
| -------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `runner`       | Declares an operator (`Operator`, `Runtime`, `Parts`), builds its apiserver clients (the `Clients` interface, with remote and loopback implementations), reads the shared `[operator]` options and runs it (`Run`). |
| `standalone`   | Registers an operator with the Grafana binary's operator target and runs it as its own process.                               |
| `inprocess`    | Wraps an operator in a `registry.BackgroundService` for the Grafana server.                                                   |
| `supervision`  | Starts an operator's services in order, stops them in reverse order and cancels the operator when one fails.                  |
| `register.go`  | Registers the built-in operators with `standalone`. It is imported by `pkg/cmd/grafana`.                                      |

`runner` and `inprocess` must not import `pkg/server`, so code the server depends on can declare and host operators. Only `standalone` imports `pkg/server`. `pkg/registry/operators` lists the operators the server hosts in-process.

## How an operator runs

```mermaid
flowchart TD
    subgraph standalone["Standalone process (target = operator)"]
        S1["standalone.Register(op) in init()"] --> S2["server.RegisterOperator"]
        S2 --> S3["ModuleServer picks the operator named by GF_OPERATOR_NAME"]
        S3 --> S4["standalone.Run: Clients from [operator] URLs + token exchange,<br/>NATS subscriber from [nats] (external only)"]
    end
    subgraph inprocess["Grafana server"]
        I0["operators.ProvideOperators lists the service"] --> I1["inprocess.New(op, cfg, registerer, awaitStart, opts)"]
        I1 --> I2["Background service starts"]
        I2 --> I3["awaitStart returns the loopback rest.Config"]
        I3 --> I4["inprocess: loopback Clients,<br/>server-owned NATS subscriber"]
    end
    S4 --> R["runner.Run"]
    I4 --> R
    R --> B["op.Build(rt) returns Parts"]
    B --> SV["supervision.Start(host services + Parts.Services)"]
    SV --> RUN["Parts.Run(ctx, ready)"]
    RUN --> RDY["ready() once caches sync"]
```

`runner.Run` does the same thing for both hosts:

1. Fills a missing logger, Prometheus registerer or tracer in the `Runtime`.
2. Calls `op.Build(rt)`. `Build` runs before any service starts, so it should only read configuration and construct clients and controllers.
3. Starts the host's services (the standalone NATS subscriber) and then `Parts.Services`, in order. If any of them fails, the operator's context is cancelled and `Run` returns that failure.
4. Runs `Parts.Run(ctx, ready)` until the context is done. `ready` marks the operator ready; the standalone host reports it on its health endpoint.
5. On shutdown, waits for `Parts.Run` to return (bounded by `Parts.ShutdownTimeout` when set) and stops the services in reverse order.

## Standalone

The Grafana binary runs an operator when the target is `operator` and `GF_OPERATOR_NAME` names a registered operator:

```sh
GF_DEFAULT_TARGET=operator GF_OPERATOR_NAME=provisioning-jobs ./bin/<os>-<arch>/grafana server target --config=conf/operator.ini
```

`standalone.Run` builds the runtime from the process configuration:

- **Apiserver clients**: `runner.NewClients(cfg)` returns `*runner.RemoteClients`. Its `RESTConfig(serverURLKey, audience)` reads the apiserver URL from `[operator] <serverURLKey>`, for example `folders_server_url` or `provisioning_server_url`. Each API group can live on its own apiserver, so each gets its own key.
- **TLS**: `[operator] tls_insecure`, `tls_cert_file`, `tls_key_file` and `tls_ca_file`.
- **Token exchange**: `[grpc_client_authentication] token` and `token_exchange_url`. Every request exchanges that token for an access token whose audience is the one passed to `RESTConfig`, usually the API group. All clients of one operator share one token exchange client and token cache.
- **Shared options**: `[operator] worker_count`, `resync_interval` and `drain_timeout`, resolved against the operator's `Defaults` into `Runtime.Options`. `[operator] log_level` sets the level of the JSON logger on stdout.
- **NATS**: when `[nats]` is enabled, the operator needs `mode = external` and `client_urls`, because it runs no embedded NATS server. If those are missing, the operator logs a warning and runs without NATS, relying on periodic re-lists, unless it sets `RequireExternalNATS`, in which case it fails at startup. When NATS is usable, `resync_interval` defaults to `Defaults.NATSResync`.

A minimal `conf/operator.ini` for the `provisioning-jobs` operator:

```ini
target = operator

[operator]
provisioning_server_url = https://localhost:6446
tls_insecure = true

[grpc_client_authentication]
token = <token>
token_exchange_url = http://localhost:6481/sign/access-token
```

Each operator's own README lists the keys it reads, for example [`folder/README.md`](folder/README.md) and [`provisioning/README.md`](provisioning/README.md).

## In-process

`inprocess.New(op, cfg, registerer, awaitStart, opts)` returns a service the Grafana server runs like any other background service:

- `cfg` and `registerer` are the server's, so the operator's metrics reach the server's `/metrics` endpoint.
- `awaitStart` blocks until the operator may start and returns the loopback `rest.Config` its clients use. It runs when the service starts, never in a Wire provider. Provisioning passes `APIBuilder.awaitLoopbackConfig`, which waits for the provisioning API's post-start hook; the repository controller also waits for bootstrap.
- `opts` (`inprocess.Options`) holds what the operator can run without: a `Tracer`, the server's NATS `Subscriber` (the server owns its lifecycle; leave it unset for an operator that must not use NATS) and `Disabled`, which keeps the service from starting.

Differences from standalone:

- `runner.NewLoopbackClients` serves every `RESTConfig` and `RESTClient` call from a copy of the loopback config. The `[operator]` server URLs, TLS keys and `[grpc_client_authentication]` are not read.
- `runner.Remote(rt.Clients)` returns `runner.ErrNotRemote`, so an operator that needs TLS settings or token exchange directly cannot run in-process.
- The `[operator]` options are not read; `rt.Options` is the operator's `Defaults`.
- There is no health endpoint; the server reports its own readiness.

Grafana's in-process operators are listed in `ProvideOperators` (`pkg/registry/operators`): the provisioning connection controller, repository controller, job queue, job cleanup and history cleanup. Each is a service in `pkg/registry/apis/provisioning` built by `newInprocessService` in `inprocess_service.go`. Provisioning's bootstrap and usage stats services are plain background services, not operators.

## When to use which

Use **standalone** when:

- The operator must scale, deploy or fail independently of the Grafana server.
- It talks to apiservers on other hosts, or needs token exchange to reach other services.

Use **in-process** when:

- The operator only needs the API groups served by the same Grafana server.
- A separate process would be overhead, for example in a single-instance on-prem install.
- The operator should start and stop with the server.

Write the operator so it works in both: read clients only through `rt.Clients`, keep NATS optional, and don't assume a health endpoint.

## Add a new operator

1. Create a package under `pkg/operators/<name>/` that declares a `runner.Operator` with a `Build` function. See [`AGENTS.md`](AGENTS.md) for the shape and conventions.
2. To run it standalone, add `standalone.Register(<name>.Operator)` to [`register.go`](register.go).
3. To run it in-process, add a Wire provider that wraps it with `inprocess.New` (see `pkg/registry/apis/provisioning/job_cleanup.go`), register the provider in `pkg/registry/apis/wireset.go`, add the service to `ProvideOperators` in `pkg/registry/operators`, then run `make gen-go`. A background service that is not an operator goes in the background service registry instead.
4. Add a README next to the operator that lists the configuration keys it reads and the permissions it needs.
