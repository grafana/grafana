# Folder Controller

Watches `Folder` objects and, for each terminating folder carrying the `folder.grafana.app/controller-cascade-delete` finalizer, deletes its subfolders, dashboards, global variables and library panels, and its alert rules where a legacy database is configured, and then releases the finalizer.

Global variables are deleted only while `grafana.dashboardGlobalVariables` evaluates to on for the folder's namespace. The controller evaluates it on every pass. While it is off, the controller does not list or delete variables, so a folder is released and its variables stay. An unknown flag reads as off, as in the folders API. Any other evaluation failure, such as a provider that is not ready or a flag value that is not a boolean, keeps the finalizer and retries. The folders API checks the requester's `variables:delete` before every async delete, whatever the flag, since the flag may be on by the time the controller runs.

Folders get the finalizer when they are created, or when their delete starts, with the `folder.asyncCascadeDeleteThroughController` feature toggle on. A delete that starts with the toggle off removes it instead.

Library panels do not need to be migrated first. Before listing or deleting panels, the controller reads their storage mode through a session on the folder namespace’s legacy database. A successful `librarypanels migration` selects unified storage. Otherwise the session reader uses the operator’s `librarypanels.dashboard.grafana.app` `dualWriterMode` setting (legacy by default); it does not fetch config from the stack. For tenants without a migration row, enable async deletion only if their panel mode matches the operator’s fallback. For example, a mode-5 tenant with a legacy-configured operator could lose its folder while panels remain in unified storage.

- **Legacy:** list panels in the folder’s `library_element` rows and delete unreferenced panels there.
- **Dual-write:** SQL is authoritative. The controller requests deletion through the dashboard API and removes the SQL row if it remains. The embedded dashboard API deletes from SQL first and attempts unified deletion in the background. Folder finalization does not wait for that background delete.
- **Unified:** discover panels in unified search and delete through the dashboard API. Stale SQL rows are ignored.

A panel referenced by a surviving dashboard blocks completion until the reference is removed. A failed storage lookup also keeps the finalizer in place; an empty unified search is not proof that a legacy folder is empty.

## Running in the Grafana server

Besides the standalone binary, Grafana can host the controller itself as a background service (`pkg/registry/apis/folders/foldercontroller`), through `pkg/operators/inprocess`. It starts only when `folder.asyncCascadeDeleteThroughController` is on at startup, so changing the toggle needs a restart, and `disable_controllers` turns it off. A folder deleted while it is off stays terminating until a controller runs.

It differs from the standalone operator in a few ways:

- It reaches the folders and dashboards APIs through the server's loopback config, so `folders_server_url`, `dashboards_server_url` and the `[operator]` token settings do not apply.
- It uses the server's unified storage client, searching as each namespace's service identity.
- Without NATS, a delete through the server's own folder API is queued in the controller as soon as the folder is marked terminating; with `[nats]` enabled, NATS deltas deliver it instead. Subfolders it has just deleted are queued directly, so a nested delete does not wait for a re-list per level. Anything else is seen on the re-list of folder keys: every 10 seconds without a watch, or the 10-minute recovery interval when `[nats]` is enabled and NATS deltas deliver changes. A folder the folder API wakes while its retry is pending waits for that retry.
- Legacy-database kinds such as alert rules and library panels come from the same registered factory, so they are covered only where it is registered and `[legacy_databases]` is configured.

## Permissions

Two identities are involved, and each needs its own permissions.

### The user who deletes the folder

The controller deletes the contents as its own identity unless it [deletes as the requester](#deleting-as-the-requester), so with the toggle on the folders API checks the requester's access to the contents on every delete, forced or not, before the folder is marked terminating. A folder that is already terminating, and a subfolder the controller deletes under one, whether as itself or as the requester recorded on that folder, are not checked again. A requester without any of these gets a `403`, and the folder is left untouched.

In addition to the permission to delete the folder itself, the requester needs:

- `alert.rules:delete` on the folder
- `dashboards:delete` on the folder
- `folders:write` on the folder, which covers its library panels
- `variables:delete` on the folder, even when global variables are not enabled, since the controller may delete them once they are

Only the folder being deleted is checked. Folder permissions are inherited and only add up, so they cover its subfolders.

### The controller

The controller authenticates with its own access token and needs access to the folders and the dashboards servers it is pointed at (`folders_server_url` and `dashboards_server_url` in the `[operator]` section): read and list folders, update folder status and remove the finalizer, delete folders, and read, list and delete dashboards, and get and delete variables. It also needs to search variables and library panels in unified storage, and get and delete library panels on the dashboard server.

Pending-deletion recovery is on by default (`[operator] pending_deletion_recovery = false` turns it off). It needs `folder.grafana.app/pendingfolderdeletions:get`, `list`, `update` and `delete`, and a folders server that serves the resource. When the folders server does not serve the resource, the controller logs a failed scan every five minutes. When the folders server passes the controller's token on to storage, its delegated permissions must include the same verbs.

The cascade integration test in `pkg/tests/apis/folder/cascade_controller_test.go` runs it with `folder.grafana.app/folders:*`, `dashboard.grafana.app/dashboards:*`, `dashboard.grafana.app/librarypanels:get`, and `dashboard.grafana.app/librarypanels:delete`.

### Deleting as the requester

With `[operator] delete_as_requester = true` (off by default), the controller deletes a folder's subfolders, dashboards and unified library panels through the apiservers as the user or service account recorded as the folder's requester (`status.cascadeDelete.requester`), so they show that requester as "deleted by" and the requester's own permissions apply. Alert rules and legacy or dual-write library panels are deleted directly in the stack's database, without checking the requester's current permissions. Alert rule recovery copies are credited to the requester; library panels deleted in the database are not. A subfolder's final deletion, when the controller releases it, is still recorded as the controller's. Reads, status updates and the release of the folder itself stay the controller's own. Because the requester is read from the folder on every pass, a cascade resumed after a restart keeps deleting as them. Every user or service account delete records its requester, so a cascade already in progress when the setting is turned on continues as the requester. A folder with no recorded requester is still emptied as the controller. This applies to a folder deleted by an access policy, and to a subfolder the controller deleted as itself before the setting was on. A recorded requester that is not a valid user or service account fails every delete of the folder's contents instead.

The controller exchanges its token for one on behalf of the requester, so its access policy needs `grafana-id-token:sign`. The token is limited to the access policy's delegated permissions, which must cover the deletes. The delete-as-requester test in `pkg/tests/apis/folder/cascade_controller_test.go` signs them as `folder.grafana.app/folders:get`, `update` and `delete`, `dashboard.grafana.app/dashboards:get` and `delete`, and `dashboard.grafana.app/librarypanels:get` and `delete`. Deleting a subfolder marks it terminating, which unified storage authorizes as an update, so `folders:update` is needed when storage checks the requester's token. Each pass exchanges once before deleting anything, so a signer that refuses the requester also stops the deletes made in the database, not just those made through the apiservers. A failed exchange is never retried as the controller. The token exchange client caches tokens, so a requester removed mid-cascade may still have alert rules and database library panels deleted until their cached token expires. The root folder's delete authorized those.

This needs a folders API that recognizes a subfolder deleted by the folder's recorded requester as part of the cascade. An older one treats each such delete as a new one from the requester. It checks the contents again, which needs more delegated permissions (`alert.rules:delete`, `dashboards:delete`, `folders:write`, and `variables:delete` where global variables are enabled). If `folder.asyncCascadeDeleteThroughController` is turned off mid-cascade, it also fails non-empty subfolders as not empty.

The requester is authorized when they delete the root folder. If they lose a permission or are removed before the cascade finishes, the deletes made through the apiservers (subfolders, dashboards and unified library panels) fail with a `403`, the folder stays terminating, and the errors show in `status.cascadeDelete.errors`. Alert rules and database library panels are not checked again, as described above.

A controller running in the Grafana server reads the same setting. It has no token to exchange, so it resolves the requester's identity itself and deletes with it. It narrows that identity's permission list to `folders:read`, `folders:write`, `folders:delete`, `dashboards:read`, `dashboards:delete`, `library.panels:read` and `library.panels:delete`. The narrowing applies only where a check reads that list. Checks made through the RBAC service load the requester's own grants, so in-process deletes are not capped the way delegated permissions cap the standalone operator's. A requester who can no longer be resolved, who has no role in the folder's org, or whose recorded ID now names another account, fails the deletes the same way.

### The stack's legacy database

Alert rules do not live in unified storage, so the controller deletes them by writing to each stack's own database instead of through an apiserver. This needs `[legacy_databases] servers` in the operator's config, including the hgapi `default` connection that maps a namespace to its server and schema, and an enterprise build that registers a provider for it. The same tenant database provider is required to resolve the library-panel mode, even for migrated tenants. The operator refuses to start without a provider. If a configured provider cannot reach one tenant, the controller retains that folder’s finalizer and retries. If using a database proxy, allow the controller to read `unifiedstorage_migration_log` and read and delete `library_element` rows. A provider that cannot be opened aborts startup.

When the alert-rule handler is enabled, configure a direct or proxy database route for every namespace targeted by `folder.asyncCascadeDeleteThroughController`. If neither route covers a namespace, the controller cannot tell whether the folder contains rules. It keeps the finalizer and retries. Restore the route to let an in-progress deletion finish; turning off the flag does not take it back from the controller.

`[operator] legacy_db_list_timeout` (10s) bounds how long a listing call may run, so a shard that accepts queries but never answers cannot hold a cascade worker; `legacy_db_delete_timeout` does the same for the delete and is `0`, unbounded, because a folder's rules are deleted in one transaction.

Both bound execution only. Waiting for a free connection is not covered, because sqlstore begins the transaction before attaching the context, so that wait is governed by `[legacy_databases] max_open_conn` and `max_idle_conn` — which default to 1 and should match the worker count. Dialling a dead host is covered by neither: that is the driver's own `timeout` in the connection string.

This operator's `[unified_alerting] deleted_rule_retention` decides only **whether** a cascade-deleted rule keeps a recovery copy, for every stack it serves: above zero saves one, zero deletes permanently. **When** that copy expires is the stack's own retention, since the cleanup job that removes it runs in the stack and only when the stack's value is above zero. So an operator above zero and a stack at zero leaves recovery copies indefinitely.
