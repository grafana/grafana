# Operators

An operator is a set of controllers that watch Grafana resources through the apiserver and act on them. The provisioning operators in `provisioning/` and the folder operator in `folder/` are examples.

You write an operator once, as a `runner.Operator`. A host then runs it in one of two ways:

|               | Standalone                                     | In-process                                         |
| ------------- | ---------------------------------------------- | -------------------------------------------------- |
| Runs as       | Its own Grafana process (`target = operator`)  | A background service in the Grafana server         |
| Apiserver     | Over the network, with TLS and token exchange  | The server's loopback config                       |
| Settings from | `[operator]`                                   | The feature's own section, such as `[provisioning]` |
| NATS          | External NATS only, optional                   | The server's subscriber, optional                  |
| Health        | Its own health endpoint                        | None: the operator's readiness isn't reported      |
| Shutdown      | Waits for `Run` up to `Parts.ShutdownTimeout`  | Always waits for `Run` to return                   |
| Registered in | `register.go`                                  | `ProvideOperators` in `pkg/registry/operators`     |

Use standalone when the operator must scale, deploy or fail separately from the server. Use in-process when it only needs the API groups the same server serves, for example in a single on-prem instance. Most operators should support both.

## How it fits together

```mermaid
flowchart LR
    op["runner.Operator<br/>(Build)"]
    subgraph standalone["Standalone process"]
        reg["register.go"] --> sa["standalone.Run<br/>remote clients, [operator]"]
    end
    subgraph server["Grafana server"]
        prov["Wire provider<br/>inprocess.New"] --> list["ProvideOperators"]
        list --> ip["inprocess.Service<br/>loopback clients, Options.Settings"]
    end
    op --> reg
    op --> prov
    sa --> run["runner.Run"]
    ip --> run
```

Both hosts end in `runner.Run`, which:

1. Calls `op.Build(rt)` to create clients and controllers.
2. Starts `Parts.Services` in order. If one fails, the operator stops with that error.
3. Runs `Parts.Run(ctx, ready)` until shutdown.
4. Waits for `Run` to return, then stops the services in reverse order.

## Packages

- `runner`: the operator types (`Operator`, `Runtime`, `Parts`, `Options`), apiserver configs (`Clients`) and `Run`.
- `standalone`: runs an operator as its own process. It is the only package that imports `pkg/server`.
- `inprocess`: wraps an operator in a background service for the server.
- `supervision`: starts and stops an operator's services.
- `register.go`: registers the built-in operators with `standalone`.

## Apiserver clients

`rt.Clients` is a `runner.Clients` with one method, `RESTConfig(serverURLKey, audience)`. Pass the operator's `[operator]` URL key for the API group, such as `folders_server_url`, and the API group as the audience. The provisioning operators use one client for the router instead (see `provisioning/README.md`). For an untyped client, use `runner.RESTClient(rt.Clients, serverURLKey, audience)`.

- Standalone (`runner.NewClients`): reads the URL from `[operator]`, applies the TLS settings and exchanges the `[grpc_client_authentication]` token for one scoped to the audience.
- In-process (`runner.NewLoopbackClients`): returns a copy of the loopback config for every call.

`runner.Remote(rt.Clients)` gives direct access to TLS and token exchange. In-process, it returns `runner.ErrNotRemote`, so use it only as the standalone fallback for a dependency the server injects in-process. An operator that needs it on the in-process path is standalone-only.

## Standalone

Both commands import this package. `register.go` registers the built-in operators and
calls `server.InitializeEnterpriseOperators()` for additional operators. Enterprise Wire
supplies them in Enterprise and Pro builds. OSS returns an empty list.

Run an operator by name:

```sh
GF_DEFAULT_TARGET=operator GF_OPERATOR_NAME=provisioning-jobs ./bin/grafana server target --config=conf/operator.ini
```

A minimal `conf/operator.ini`:

```ini
target = operator

[operator]
router_url = https://localhost:6460
tls_insecure = true

[grpc_client_authentication]
token = <token>
token_exchange_url = http://localhost:6481/sign/access-token
```

The shared `[operator]` keys are `worker_count`, `resync_interval`, `drain_timeout`, `log_level` and the TLS keys (`tls_insecure`, `tls_cert_file`, `tls_key_file`, `tls_ca_file`). NATS is off by default for the operator target. To use it, set `[nats] enabled = true`, `mode = external` and `client_urls`. Without NATS, controllers that support it list and watch through the apiserver instead. If NATS is enabled without an external server, an operator that sets `RequireExternalNATS` fails at startup. Each operator's README lists its own keys, for example [`provisioning/README.md`](provisioning/README.md).

On shutdown, the standalone host waits for `Parts.Run` to return for up to `Parts.ShutdownTimeout`, or forever when it's zero. It then stops the operator's services with no deadline. To bound total shutdown time, set a deadline in the deployment, such as a termination grace period.

## In-process

`inprocess.New(op, cfg, registerer, awaitStart, opts)` returns a background service:

- `awaitStart` waits until the operator may start and returns the loopback config. It runs when the service starts, never in a Wire provider.
- `opts.Settings` overrides the operator's `Defaults`. The server doesn't read `[operator]`.
- `opts.Subscriber` is the server's NATS subscriber. Leave it unset to run without NATS.
- `opts.Tracer` is the server's tracer.
- `opts.Disabled` keeps the service from starting.

Some services can't be built from a loopback config, such as secret decryption or routed resource clients. The host passes the server's own instances to the operator as options.

### Example: provisioning

`provisioning/inprocess.go` runs the four provisioning operators in the server: repository, connection, job queue and jobs.

- `ProvideServerHost` builds one `ServerHost` with what the four share: the provisioning API builder, settings, metrics registry and informer metrics.
- Each `Provide*Service` takes the `ServerHost`, calls the standalone constructor (for example `NewRepoOperator`) and passes:
  - the provisioning API's services as `Option`s, such as `WithRepositoryFactory`, `WithResourceClients` and `WithHistoryWriter`;
  - settings from `[provisioning]`, through `WithRepositorySettings`, `WithJobQueueConfig`, `WithJobsSettings` and `inprocess.Options.Settings`.
- The repository controller also waits for the bootstrap repository before starting.
- `ProvideOperators` lists the four services, and the server runs them as background services.

Enterprise repository and connection types work in both modes, built in different places:

- **In-process**: Enterprise Wire builds the API builder's factories (`ProvideEnterpriseFactoryFromConfig`, `ProvideEnterpriseConnectionFactoryFromConfig`). `ServerHost.options` passes them to the operators with `WithRepositoryFactory` and `WithConnectionFactory`.
- **Standalone**: there is no API builder, so Enterprise registers `RegisterRunnerOptions` hooks that build the same types. Only the exported standalone values (`RepoOperator`, `JobsOperator` and so on) apply these hooks.

## Add a new operator

1. **Write it.** Create `pkg/operators/<name>/` and export a `runner.Operator` with a `Build` function. Follow the rules in [`AGENTS.md`](AGENTS.md).
2. **Run it standalone.** Add `standalone.Register(<name>.Operator)` to [`register.go`](register.go). Document its `[operator]` keys and permissions in a README next to it.
3. **Run it in-process** (optional):
   1. If the server must pass its own services, export a constructor that takes options, like `provisioning.NewRepoOperator(opts ...Option)`.
   2. Next to the operator, add a Wire provider that returns a named type wrapping `inprocess.New`. Read its settings from the feature's config section. Share common dependencies through one host type, as `ServerHost` does.
   3. Register the provider in `pkg/registry/apis/wireset.go` and add the type to `ProvideOperators`.
   4. Run `make gen-go`. If Enterprise Wire output changes, open a matching `grafana-enterprise` PR and merge both together.
4. **Test it.** Test `Build` with the `Clients` of each host the operator supports. For in-process operators, run the operator through `inprocess.New` against a fake API (see `provisioning/inprocess_test.go`) and extend the `ProvideOperators` test. If it supports both hosts, test the loopback path with the server's injected options. A standalone-only operator should test that `Build` rejects loopback clients.
