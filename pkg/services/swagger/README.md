# Swagger

This package serves `/swagger`, the Swagger-based navigator for the Grafana HTTP API.

It runs in one of two modes. Both use the same handler, so the page is the same in either mode:

- **On the core HTTP server.** This is what `target = all` (the default) does. `server.New` (`pkg/server/server.go`) calls `RegisterRoutes`, which adds the routes to the core `RouteRegister` before the HTTP server binds them. The package isn't imported by `pkg/api` and isn't a Wire provider, so changing it never touches the HTTP API or the OSS and Enterprise Wire graphs. `pkg/tests/api/swagger` checks that a started server serves the routes.
- **Standalone**, under the `swagger-server` target. This mode runs its own HTTP server and is meant for deployments that serve the page separately from the API.

## Files

| File                     | Contents                                                                                                                                 |
| ------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------- |
| `handler.go`             | Renders the page from the embedded `swagger.html`, and registers the routes on the core server.                                          |
| `swagger_service.go`     | The standalone dskit service: its HTTP server, middleware chain and routes.                                                              |
| `context_middleware.go`  | Adds a minimal `ReqContext` to each request, which holds the CSP nonce and the request logger.                                           |
| `recovery_middleware.go` | Turns a panic into a 500. `middleware.Recovery` can't be used here because it needs the template set from `web.Renderer`, which this service doesn't install. |

## Running the standalone server

From the repository root:

```bash
go run ./pkg/cmd/grafana server target --homepath=$PWD cfg:target=swagger-server
```

Or, with a binary built by `make build-backend`:

```bash
./bin/grafana server target --homepath=$PWD cfg:target=swagger-server
```

The page is then at http://localhost:3000/swagger.

You must use the `target` subcommand. Plain `grafana server` always starts the full server and ignores `target`, which is also why `make run` can't start this service. `cfg:` overrides are applied after `conf/custom.ini` is read, so you don't need to change any config files.

The service listens on `[server] http_port`, the same setting the core server uses. If Grafana is already running, add a free port, for example `cfg:server.http_port=3009`.

### Frontend assets

The page loads its bundle from `public/build-swagger`, which the normal frontend dev server doesn't build. Run `yarn build:swagger` once, or `yarn start:swagger` to rebuild on change. Without the bundle, `/swagger` returns a 500.

## Routes

| Route         | Description                                  |
| ------------- | -------------------------------------------- |
| `/swagger`    | The API navigator                            |
| `/swagger-ui` | Deprecated, redirects to `/swagger`          |
| `/public/*`   | The swagger bundle and the OpenAPI spec files |
| `/apis/discovery/*`, `/openapi/v3`, `/openapi/v3/*` | The router's discovery documents and OpenAPI specs, proxied (standalone only, when `[swagger] router_url` is set) |
| `/` | The pods page, with `[swagger] router_pods_dns`. Otherwise the router status page, with `default_view = status`. Otherwise a 404 (standalone only) |
| `/pods`, `/pods/<ip>/...` | Per-pod router pages (standalone only, when `[swagger] router_pods_dns` is set) |
| `/metrics`    | Prometheus metrics (standalone only)         |
| `/-/health`   | Liveness check (standalone only)             |

## Deploying separately

The page also requests `/openapi/v3`, `/apis` and `/apis/iam.grafana.app/v0alpha1/whoami` (see `public/swagger/apiSpecs.ts` and `public/swagger/whoami.ts`). The Grafana API serves those, not this service. A standalone deployment therefore needs a proxy that sends `/swagger` and `/public` here and the API paths to the core server, the same setup the frontend service (`pkg/services/frontend`) uses. Without the proxy, the page still renders, but the API picker lists only the two Grafana specs and no user is shown.

The proxy is also expected to handle what the core server would. The standalone server:

- Serves plain HTTP only. `protocol`, `cert_file` and `cert_key` are ignored, so terminate TLS at the proxy.
- Ignores `serve_from_sub_path`. The proxy has to strip the sub-path before forwarding.
- Serves `/metrics` on `http_port` without authentication. `[metrics] enabled` and the `basic_auth_*` settings don't apply, so don't expose `/metrics` through the proxy.

## Reading the router status without a Grafana login

The router's status page (`swagger?router=status`) reads `/apis/discovery/v1alpha2/status`, which the router only serves to an authenticated requester. A standalone swagger server can make those reads itself, signed as an access policy, so a deployment inside a private network doesn't need a separate proxy that signs them. Set, in `[swagger]`:

| Key                          | Meaning                                                                                       |
| ---------------------------- | --------------------------------------------------------------------------------------------- |
| `router_url`                 | The router's address. The proxy is off when it is empty.                                      |
| `router_token_exchange_url`  | The token exchange service.                                                                   |
| `router_access_policy_token` | The access policy's token. The policy needs the router's status permission, `discovery/status:get`. |
| `router_audience`            | The audience the router accepts.                                                              |
| `router_token_namespace`     | The namespace to sign for. Default `*`.                                                       |

When `router_url` is `https`, the router's certificate is verified against the system's CAs. For a private CA or a self-signed certificate, set:

| Key              | Meaning                                                                                                                                                              |
| ---------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `router_ca_file` | A PEM bundle to verify the router's certificate against. A self-signed certificate can be its own entry. Applies to `router_url` and to the pods. The file is checked every 10 seconds and followed when it changes, so a rotated certificate, such as one cert-manager updates in a mounted volume, needs no restart. A file that can't be read or parsed keeps the previous CA.                    |
| `router_insecure` | Turns certificate verification off, like `curl -k`, and wins over `router_ca_file`. For troubleshooting only: anything between the server and the router can read the token it sends. It logs a warning at start. |

The proxy serves only `GET` and `HEAD` for `/apis/discovery/...` and `/openapi/v3...`, on canonical paths, with or without one trailing slash. Everything else, such as another group's resources or `whoami`, is a 404 and never reaches the router, because the access policy's identity would be passed on to any group's backend. It drops the caller's `Cookie`, `Authorization` and `X-Access-Token`, and logs the `Tailscale-User-Login` header, if there is one, with each request.

The standalone server has no login of its own. Put it where only the people who may read the router status can reach it, such as a private network, and keep `/metrics` off the path they use.

### Each router pod's status

Router pods build their routes from their own source, so they should agree but can drift. With `router_pods_dns` set to a headless Service for the router's pods (publishing not-ready addresses too, so a pod that is stuck still shows), the server also serves:

| Key                           | Meaning                                                                                      |
| ----------------------------- | -------------------------------------------------------------------------------------------- |
| `router_pods_dns`             | The headless Service's DNS name. It resolves to one address per pod. Resolved at most every 5 seconds. |
| `router_pods_tls_server_name` | The name the pods' certificates are for, when `router_url` is `https`: a pod is reached by IP. |

- `/` and `/pods` list each pod with how it is doing: whether it is ready, its reconciler's phase and last run, its load failures, and the groups whose breaker is not ok. Below that, the groups that the pods don't all serve from the same source and key are laid out with what each pod serves them from. The pods are named by what each reports in its status (`POD_NAME`), or by address for a router that doesn't report one.
- `/pods/<ip>/` is that pod's status page, and `/pods/<ip>/swagger?router=manifests` its manifests. The page's URLs are all relative, so it needs no change under the prefix, and the links on the pods page are relative too, so a proxy in front can mount the server at a path such as `/router/status/`. Only an address that the DNS name currently resolves to is served, and each pod is reached on the port of `router_url`. Anything else is a 404, so a request can't name another host.

The router's Service answers from whichever pod the load balancer picks, so a status read there changes from one refresh to the next. That is why `/` lists the pods when there are pods to list. The Service's own view stays at `/swagger?router=status`.

Without `router_pods_dns`, `default_view = status` makes `/` the status page of the router at `router_url`, so its URL needs no query. `default_view` takes only `status`, and the page needs a frontend that reads it from the page's `swagger-default-view` tag.

