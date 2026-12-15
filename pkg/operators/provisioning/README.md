# Provisioning operators

Git sync runs four operators. Each runs standalone (`GF_OPERATOR_NAME=<name>`) or in-process in the Grafana server. See [`../README.md`](../README.md) for how hosting works.

| Name                      | What it does                                                                             |
| ------------------------- | ---------------------------------------------------------------------------------------- |
| `provisioning-repo`       | Watches repositories: health checks and queueing sync jobs.                              |
| `provisioning-connection` | Watches connections.                                                                     |
| `provisioning-jobqueue`   | Claims and runs jobs.                                                                    |
| `provisioning-jobs`       | Fails jobs whose claim expired, and optionally deletes old `HistoricJobs`.               |

## How jobs run

- Creating a `Job` queues work. `provisioning-jobqueue` drivers claim one job at a time under a lease, so only one worker processes it.
- The worker renews the lease while it runs. It retries transient renewal errors, up to three in a row, and aborts the job as soon as it loses the lease or the job is gone.
- If a claim isn't renewed in time, for example because the driver crashed, `provisioning-jobs` marks the job failed, removes it from the queue and writes it to `HistoricJobs`. The job isn't retried, so resubmit it.
- New-job notifications cut latency. A periodic resync (`job_interval`) picks up jobs that were missed.
- When a job finishes, it's marked complete and a copy is written to `HistoricJobs`. History can instead live in Loki. In that case, leave `history_expiration` at `0`.

## Configuration

Besides the shared `[operator]` keys in [`../README.md`](../README.md), standalone operators read:

- `[operator] provisioning_server_url`: the provisioning API server, for example `https://localhost:6446`. Not read when `[provisioning] router_client` is enabled.
- `[operator] dashboards_server_url` and `folders_server_url`: the apiservers for the resources that repositories sync. Required by `provisioning-repo` and `provisioning-jobqueue`, and not read when `[provisioning] router_client` is enabled.
- `[operator] aggregated_server_url`: the apiserver for every other resource group. Required when `[provisioning] router_client` is enabled, and by the same operators when an active resource group has no dedicated server URL.
- `[grpc_client_authentication] token` and `token_exchange_url`: the token exchanged for API access tokens.
- `[secrets_manager] grpc_server_address` and its TLS keys: decrypts repository and connection secrets.

`provisioning-jobqueue` also reads `concurrent_drivers` (default `3`), `max_sync_workers` (`10`), `max_job_timeout` (`20m`), `job_interval` (`30s`) and `lease_renewal_interval` (`20s`) from `[operator]`.

`provisioning-jobs` also reads, from `[operator]`:

- `cleanup_interval` (default `60s`): how long a claim lasts without renewal before the job is marked failed.

Keep `lease_renewal_interval` below `cleanup_interval`. If renewal is slower than expiry, `provisioning-jobs` can fail a healthy running job before its next renewal. With the defaults, 20 and 60 seconds, the third renewal attempt falls right at the expiry threshold, so if the first two fail, latency can let the claim expire first. Set a shorter renewal interval if you need more retry margin.
- `history_expiration` (default `0`): if greater than zero, deletes `HistoricJobs` older than this.

In-process, the `[operator]` keys don't apply. The server passes in its own settings instead:

- From `[provisioning]`: `resync_interval` (the repository and connection controllers' resync), `job_poll_interval` (the job queue's resync, instead of `job_interval`), `history_expiration` (used unless job history is stored in Loki), `max_file_size`, `sync_resource_timeout`, `allow_image_rendering`, `max_incremental_changes`, `min_sync_interval` and `webhook_secret_rotation_interval`.
- Fixed in code: 3 drivers, a 20 minute job timeout, 10 sync workers, 10 parallel operations, a 60 second claim expiry and lease renewal every 20 seconds.

`config.go` and `settings.go` list every standalone key; `inprocess.go` shows the in-process settings.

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
GF_DEFAULT_TARGET=operator GF_OPERATOR_NAME=provisioning-jobqueue GF_SERVER_HTTP_PORT=3101 ./bin/grafana server target --config=conf/operator.ini
```

Start `provisioning-repo` and `provisioning-jobs` the same way, each with its own `GF_OPERATOR_NAME` and a different `GF_SERVER_HTTP_PORT`, such as `3102` and `3103`. Each process serves its health endpoint on that port.

5. Get an access token and queue a job. Set `REPO_NAME` to an existing, healthy repository.

```sh
export ACCESS_TOKEN=$(curl -X POST http://localhost:6481/sign/access-token \
  -H "X-Realms: [{\"type\":\"system\",\"identifier\":\"system\"}]" \
  -H "X-Org-ID: 0" \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer ProvisioningAdminToken" \
  -d '{"namespace": "*", "audiences": ["provisioning.grafana.app"]}' | jq -r '.data.token')

REPO_NAME=my-repo
curl -X POST "https://localhost:6446/apis/provisioning.grafana.app/v0alpha1/namespaces/default/repositories/${REPO_NAME}/jobs" \
  -H "Content-Type: application/json" --insecure \
  -H "X-Access-Token: Bearer $ACCESS_TOKEN" \
  -d '{"action": "pull", "pull": {"incremental": false}}'
```

6. `provisioning-jobqueue` claims the job, updates its status and writes it to `HistoricJobs` when it finishes.

For TLS against a real server, set `tls_insecure = false` and `tls_ca_file`. Add `tls_cert_file` and `tls_key_file` for mutual TLS.
