# Operators

An operator is a set of controllers that watch Grafana resources through the apiserver and act on them. Examples are the provisioning operators in `provisioning/` and the folder operator in `folder/`.

You declare an operator once, as a `runner.Operator`. It can then run in two ways:

- **Standalone**: as its own Grafana process (`target = operator`), talking to the apiserver over the network.
- **In-process**: as a background service inside the Grafana server, on the server's loopback apiserver config.

The operator code is the same in both cases. Only the host changes. The host gives the operator its apiserver config, NATS subscriber, settings, logger and metrics.

## Packages

| Package       | What it does                                                                                              |
| ------------- | --------------------------------------------------------------------------------------------------------- |
| `runner`      | Declares an operator (`Operator`, `Runtime`, `Parts`), gives it apiserver configs (`Clients`) and runs it. |
| `standalone`  | Runs an operator as its own process. Only this package imports `pkg/server`.                              |
| `inprocess`   | Wraps an operator in a background service for the Grafana server.                                         |
| `supervision` | Starts an operator's services in order and stops them in reverse order.                                   |
| `register.go` | Registers the built-in operators with `standalone`.                                                       |

In-process operators are listed in `ProvideOperators` in `pkg/registry/operators`.

## How an operator runs

```mermaid
flowchart TD
    subgraph standalone["Standalone process"]
        S1["register.go: standalone.Register(op)"] --> S2["GF_OPERATOR_NAME picks the operator"]
        S2 --> S3["Remote clients from [operator] URLs and token exchange,<br/>settings from [operator], external NATS"]
    end
    subgraph inprocess["Grafana server"]
        I1["Wire provider: inprocess.New(op, ..., Options)"] --> I2["Listed in ProvideOperators"]
        I2 --> I3["Waits for the loopback config"]
        I3 --> I4["Loopback clients,<br/>settings from the feature's own section, server NATS"]
    end
    S3 --> R["runner.Run"]
    I4 --> R
    R --> B["op.Build(rt) returns Parts"]
    B --> SV["Start Parts.Services"]
    SV --> RUN["Parts.Run(ctx, ready)"]
```

`runner.Run` works the same way for both hosts:

1. It calls `op.Build(rt)`. `Build` only reads settings and creates clients and controllers.
2. It starts `Parts.Services` in order. If one fails, the operator stops with that error.
3. It runs `Parts.Run(ctx, ready)` until shutdown. `ready()` marks the operator as ready.
4. On shutdown, it waits for `Parts.Run` to return, then stops the services in reverse order. Standalone stops waiting after `Parts.ShutdownTimeout`, if set. In-process always waits, because the server may stop the apiserver as soon as the operator returns.

## Standalone

Start an operator with:

```sh
GF_DEFAULT_TARGET=operator GF_OPERATOR_NAME=provisioning-jobs ./bin/<os>-<arch>/grafana server target --config=conf/operator.ini
```

A standalone operator reads everything from the process config:

- **Apiserver**: `[operator] <group>_server_url`, for example `provisioning_server_url`. Each API group can live on its own apiserver.
- **TLS**: `[operator] tls_insecure`, `tls_cert_file`, `tls_key_file`, `tls_ca_file`.
- **Token exchange**: `[grpc_client_authentication] token` and `token_exchange_url`. Each request swaps the token for one scoped to the API group.
- **Settings**: `[operator] worker_count`, `resync_interval`, `drain_timeout` and `log_level`.
- **NATS**: only external NATS (`[nats] mode = external` and `client_urls`). Without it, the operator falls back to re-listing, or fails at startup if it sets `RequireExternalNATS`.

A minimal `conf/operator.ini`:

```ini
target = operator

[operator]
provisioning_server_url = https://localhost:6446
tls_insecure = true

[grpc_client_authentication]
token = <token>
token_exchange_url = http://localhost:6481/sign/access-token
```

Each operator's README lists its own keys, for example [`provisioning/README.md`](provisioning/README.md).

## In-process

`inprocess.New(op, cfg, registerer, awaitStart, opts)` returns a background service for the Grafana server:

- `awaitStart` waits until the operator may start and returns the loopback config. It runs when the service starts, never in a Wire provider.
- `opts.Settings` replaces the operator's `Defaults`. The server doesn't read `[operator]`, so the feature that owns the operator reads its settings from its own section, for example `[provisioning]`.
- `opts.Subscriber` is the server's NATS subscriber. Leave it unset if the operator must not use NATS.
- `opts.Disabled` keeps the service from starting.

Some things work differently in-process:

- Every `Clients.RESTConfig` call returns the loopback config, whatever the URL key. TLS and token exchange settings aren't read.
- `runner.Remote(rt.Clients)` fails with `runner.ErrNotRemote`, so an operator that needs TLS or token exchange directly can only run standalone.
- Some services can't be built from the loopback config, such as secret decryption or routed resource clients. The host passes the server's own services to the operator instead.
- There is no health endpoint. The server reports its own readiness.

### Example: provisioning

`provisioning/inprocess.go` runs the four provisioning operators (repository, connection, job queue and jobs) in the server. Wire builds one `ServerHost` (`ProvideServerHost`) with what the four share. Each `Provide*Service` takes it and the standalone definition (for example `NewRepoOperator`), and passes the operator:

- the provisioning API's services as `Option`s, such as `WithRepositoryFactory`, `WithResourceClients` and `WithHistoryWriter`;
- settings read from `[provisioning]`, such as `WithRepositorySettings`, `WithJobQueueConfig`, `WithJobsSettings` and `inprocess.Options.Settings`.

The exported standalone definitions (`RepoOperator`, `JobsOperator` and so on) take no options. They build everything from `[operator]`, plus any hooks registered with `RegisterRunnerOptions`, which Grafana Enterprise uses. Those hooks don't apply in-process.

The repository controller also waits for the bootstrap repository before it starts. Bootstrap and usage stats are plain background services, not operators.

## When to use which

Use **standalone** when the operator must scale, deploy or fail separately from the server, or when it talks to apiservers on other hosts.

Use **in-process** when the operator only needs the API groups the same server serves, and should start and stop with it, for example in a single on-prem instance.

Write the operator so it can run both ways. Get configs only from `rt.Clients`, keep NATS optional, and let the host pass in services that the loopback config can't build.

## Add a new operator

1. Create `pkg/operators/<name>/` with a `runner.Operator`. See [`AGENTS.md`](AGENTS.md).
2. To run it standalone, add `standalone.Register(<name>.Operator)` to [`register.go`](register.go).
3. To run it in-process, add a Wire provider that calls `inprocess.New` next to the operator (see `provisioning/inprocess.go`). Register the provider in `pkg/registry/apis/wireset.go`, add the service to `ProvideOperators`, and run `make gen-go`.
4. Add a README that lists the operator's settings and the permissions it needs.
