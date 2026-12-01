# Provisioning operators

Git sync runs four operators. Each runs standalone (`GF_OPERATOR_NAME=<name>`) or in-process in the Grafana server. See [`../README.md`](../README.md) for how hosting works.

| Name                      | What it does                                                                             |
| ------------------------- | ---------------------------------------------------------------------------------------- |
| `provisioning-repo`       | Watches repositories: health checks and queueing sync jobs.                              |
| `provisioning-connection` | Watches connections.                                                                     |
| `provisioning-jobqueue`   | Claims and runs jobs.                                                                    |
| `provisioning-jobs`       | Requeues or fails jobs whose claim expired, and optionally deletes old `HistoricJobs`.   |

## How jobs run

- Creating a `Job` queues work. `provisioning-jobqueue` drivers claim one job at a time under a lease, so only one worker processes it.
- The worker renews the lease while it runs. If renewal fails, processing stops. If a driver crashes or loses its lease, `provisioning-jobs` makes the job claimable again, so each job runs at least once.
- New-job notifications cut latency. A periodic resync (`job_interval`) picks up jobs that were missed.
- When a job finishes, it's marked complete and a copy is written to `HistoricJobs`. History can instead live in Loki. In that case, leave `history_expiration` at `0`.

## Configuration

Besides the shared `[operator]` keys in [`../README.md`](../README.md), standalone operators read:

- `[operator] provisioning_server_url`: the provisioning API server, for example `https://localhost:6446`.
- `[operator] dashboards_server_url`, `folders_server_url`, and optionally `aggregated_server_url`: the apiservers for the resources that repositories sync. Required by `provisioning-repo` and `provisioning-jobqueue`.
- `[grpc_client_authentication] token` and `token_exchange_url`: the token exchanged for API access tokens.
- `[secrets_manager] grpc_server_address` and its TLS keys: decrypts repository and connection secrets.

`provisioning-jobqueue` also reads `concurrent_drivers` (default `3`), `max_sync_workers` (`10`), `max_job_timeout` (`20m`), `job_interval` (`30s`) and `lease_renewal_interval` from `[operator]`.

`provisioning-jobs` also reads, from `[operator]`:

- `cleanup_interval`: how long a claim lasts without renewal before the job is requeued or failed.
- `history_expiration` (default `0`): if greater than zero, deletes `HistoricJobs` older than this.

In-process, the server reads these from `[provisioning]` and passes them in, so the `[operator]` keys don't apply. `config.go` and `settings.go` list every key each reader expects.

## Run a job locally

1. Build Grafana with `make build`.
2. Start the provisioning API server, the secrets service, unified storage and auth.
3. Create `conf/operator.ini`:

```ini
[database]
ensure_default_org_and_user = false
skip_migrations = true

[operator]
provisioning_server_url = https://localhost:6446
dashboards_server_url = https://localhost:6446
folders_server_url = https://localhost:6446
tls_insecure = true

[grpc_client_authentication]
token = ProvisioningAdminToken
token_exchange_url = http://localhost:6481/sign/access-token

[secrets_manager]
grpc_server_address = <secrets-service-address>
```

4. Start the job queue operator:

```sh
GF_DEFAULT_TARGET=operator GF_OPERATOR_NAME=provisioning-jobqueue ./bin/grafana server target --config=conf/operator.ini
```

Start `provisioning-repo` and `provisioning-jobs` the same way, with their own `GF_OPERATOR_NAME`.

5. Get an access token and queue a job. The repository must be healthy.

```sh
export ACCESS_TOKEN=$(curl -X POST http://localhost:6481/sign/access-token \
  -H "X-Realms: [{\"type\":\"system\",\"identifier\":\"system\"}]" \
  -H "X-Org-ID: 0" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer ProvisioningAdminToken" \
  -d '{"namespace": "*", "audiences": ["provisioning.grafana.app"]}' | jq -r '.data.token')

curl -X POST https://localhost:6446/apis/provisioning.grafana.app/v0alpha1/namespaces/default/repositories/<repo>/jobs \
  -H "Content-Type: application/json" --insecure \
  -H "X-Access-Token: Bearer $ACCESS_TOKEN" \
  -d '{"action": "pull", "pull": {"incremental": false}}'
```

6. `provisioning-jobqueue` claims the job, updates its status and writes it to `HistoricJobs` when it finishes.

For TLS against a real server, set `tls_insecure = false` and `tls_ca_file`. Add `tls_cert_file` and `tls_key_file` for mutual TLS.
