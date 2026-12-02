# Folder Controller

Watches `Folder` objects and, for each terminating folder carrying the `folder.grafana.app/controller-cascade-delete` finalizer, deletes its subfolders and dashboards, and its alert rules where a legacy database is configured, and then releases the finalizer.

Folders get the finalizer when they are created, or when their delete starts, with the `folder.asyncCascadeDeleteThroughController` feature toggle on. A delete that starts with the toggle off removes it instead.

Before releasing a terminating folder, the controller requires an explicit zero from `folders/{uid}/librarypanelcount`. The folder API resolves the tenant's library-panel migration status on each check. It counts legacy SQL in legacy and dual-write modes, and unified storage after migration; the mirror is not evidence of presence or absence. Deploy the folder API with this subresource and grant the controller `get` on it before upgrading the controller. An unavailable owner, unsupported API, or remaining panel holds the finalizer for retry. This check does not delete panels.

To unblock a folder that still owns panels, resolve dashboard references and remove the panels through the tenant’s owning library-panel API. The controller checks again on retry; no operator configuration change is needed when panels migrate.

## Permissions

Two identities are involved, and each needs its own permissions.

### The user who deletes the folder

The controller deletes the contents as its own identity, so with the toggle on the folders API checks the requester's access to the contents on every delete, forced or not, before the folder is marked terminating. A folder that is already terminating, and a subfolder the controller deletes under one, are not checked again. A requester without any of these gets a `403`, and the folder is left untouched.

In addition to the permission to delete the folder itself, the requester needs:

- `alert.rules:delete` on the folder
- `dashboards:delete` on the folder
- `folders:write` on the folder's parent (General for a root folder)
- `variables:delete` on the folder, only when global variables are enabled

Only the folder being deleted is checked. Folder permissions are inherited and only add up, so they cover its subfolders.

### The controller

The controller authenticates with its own access token and needs access to the folders and the dashboards servers it is pointed at (`folders_server_url` and `dashboards_server_url` in the `[operator]` section): read and list folders, update folder status and remove the finalizer, delete folders, and read, list and delete dashboards.

The cascade integration test in `pkg/tests/apis/folder/cascade_controller_test.go` runs it with `folder.grafana.app/folders:*` and `dashboard.grafana.app/dashboards:*`.

### The stack's legacy database

Alert rules do not live in unified storage, so the controller deletes them by writing to each stack's own database instead of through an apiserver. This needs `[legacy_databases] servers` in the operator's config, including the hgapi `default` connection that maps a namespace to its server and schema, and an enterprise build that registers a provider for it. Without either the cascade covers unified storage alone and leaves alert rules behind; the kinds it does cover are named in a log line at startup. A provider that cannot be opened aborts startup rather than quietly skipping rules.

`[operator] legacy_db_list_timeout` (10s) bounds how long a listing call may run, so a shard that accepts queries but never answers cannot hold a cascade worker; `legacy_db_delete_timeout` does the same for the delete and is `0`, unbounded, because a folder's rules are deleted in one transaction.

Both bound execution only. Waiting for a free connection is not covered, because sqlstore begins the transaction before attaching the context, so that wait is governed by `[legacy_databases] max_open_conn` and `max_idle_conn` — which default to 1 and should match the worker count. Dialling a dead host is covered by neither: that is the driver's own `timeout` in the connection string.

This operator's `[unified_alerting] deleted_rule_retention` decides only **whether** a cascade-deleted rule keeps a recovery copy, for every stack it serves: above zero saves one, zero deletes permanently. **When** that copy expires is the stack's own retention, since the cleanup job that removes it runs in the stack and only when the stack's value is above zero. So an operator above zero and a stack at zero leaves recovery copies indefinitely.
