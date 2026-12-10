---
description: Learn what the Admin, Editor, Viewer, and None roles can do in Git Sync, and which Git Sync RBAC permissions each role receives by default.
keywords:
  - git sync
  - permissions
  - roles
  - rbac
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Git Sync roles
menuTitle: Roles
weight: 100
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/roles/
---

# Git Sync roles

If you apply org-level permissions, users can do the following with Git Sync.

Understanding which permissions each basic role receives helps you create custom roles or understand exactly what access users have. The tables below show which Git Sync permissions are granted to each role by default. To create custom roles with RBAC, refer to [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/).

{{< admonition type="note" >}}
The `provisioning.settings:read` permission is granted to all roles (Viewer and above) and allows viewing Git Sync system settings, which is necessary for the UI to display properly. This does not grant access to modify settings or manage repositories.
{{< /admonition >}}

## Admin role

In Grafana OSS and Enterprise, you need to have the `Admin` role to set up and manage Git Sync repositories and connections. In Grafana Cloud, the equivalent role is **Grafana Cloud Admin** or **Admin** at the organization level.

As an Admin you can:

- Configure new Git Sync repositories and connections
- Update repository settings (URL, branch, path, sync interval, webhook configuration)
- Delete repository connections
- Manage authentication credentials and Git provider connections
- Manually trigger sync operations (pull from Git)
- View sync status, logs, and statistics
- Access the Provisioning admin UI at **Administration > General > Provisioning**

Users with the `Admin` role receive full access to Git Sync infrastructure:

| Permission Category      | Specific Permissions                                                                                                                              | What This Allows                                                                                                                        |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| **Repositories**         | `provisioning.repositories:create`<br>`provisioning.repositories:read`<br>`provisioning.repositories:write`<br>`provisioning.repositories:delete` | Create new repositories<br>View repository configurations<br>Update repository settings (branch, path, interval)<br>Delete repositories |
| **Connections**          | `provisioning.connections:create`<br>`provisioning.connections:read`<br>`provisioning.connections:write`<br>`provisioning.connections:delete`     | Create Git provider connections<br>View connection details<br>Update connection settings<br>Delete connections                          |
| **Jobs**                 | `provisioning.jobs:create`<br>`provisioning.jobs:read`<br>`provisioning.jobs:write`<br>`provisioning.jobs:delete`                                 | Create jobs<br>View sync jobs<br>Modify sync job settings<br>Cancel/delete sync jobs                                                    |
| **History & Monitoring** | `provisioning.historicjobs:read`<br>`provisioning.stats:read`                                                                                     | View sync job history<br>View Git Sync statistics and metrics                                                                           |
| **Settings**             | `provisioning.settings:read`                                                                                                                      | View Git Sync system settings                                                                                                           |

## Editor role

Users with the `Editor` role can work with provisioned dashboards and folders. Their specific capabilities depend on the folder-level and dashboard-level permissions assigned to them.

**Organization-level capabilities**:

- View dashboard preview links in pull requests

**Resource access** depends on folder/dashboard permissions:

- **Folder Editor or Admin**: Create, edit, and delete dashboards within the folder; create subfolders; changes sync to Git
- **Folder Viewer**: View dashboards only within that folder
- **Dashboard Editor or Admin**: Edit specific dashboards; changes sync to Git (even without folder edit access)
- **Dashboard Viewer**: View specific dashboards only

Editors don't need access to the Provisioning admin UI or repository configuration. Refer to [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/) and [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/) for details.

Users with the `Editor` role can create and manage jobs, except admin-only jobs, but not infrastructure configuration:

| Permission Category  | Specific Permissions                                                                                              | What This Allows                                                                     |
| -------------------- | ----------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| **Jobs**             | `provisioning.jobs:create`<br>`provisioning.jobs:read`<br>`provisioning.jobs:write`<br>`provisioning.jobs:delete` | Create jobs<br>View sync jobs<br>Modify sync job settings<br>Cancel/delete sync jobs |
| **Read-Only Access** | `provisioning.repositories:read`<br>`provisioning.settings:read`                                                  | View repository configurations<br>View Git Sync settings                             |

{{< admonition type="note" >}}
`provisioning.jobs:create` allows editors to create jobs, subject to the relevant `dashboards:*` and `folders:*` permissions. However, **only Admins can trigger a manual sync (pull from Git), push (export), migrate, and orphan-resource clean-up**, which also require the `provisioning.repositories:write` permission. Editors can save their own changes through the files API but can't run these jobs. Refer to [Job actions and required permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#job-actions-and-required-permissions) for more details.
{{< /admonition >}}

`Editors` can access resources based on the folder/dashboard assignments:

- `dashboards:create`, `dashboards:read`, `dashboards:write`, `dashboards:delete` - On folders/dashboards where assigned Folder Editor or Dashboard Editor
- `folders:create`, `folders:read`, `folders:write`, `folders:delete` - On folders where assigned Folder Editor

## Viewer role

Users with the `Viewer` role can view provisioned resources. Their access to specific dashboards and folders depends on the permissions assigned to them.

**Organization-level capabilities**:

- Read Git Sync settings, via the `provisioning.settings:read` permission
- View dashboard preview links in pull requests

**Resource access** depends on folder and dashboard permissions:

- **Folder Viewer**: View all dashboards and subfolders within that folder
- **Dashboard Viewer**: View specific dashboards (even if they don't have folder access)
- Cannot edit dashboards or manage Git Sync repositories

Users with Viewer role have read-only access to Git Sync:

| Permission Category  | Specific Permissions                                             | What This Allows                                                           |
| -------------------- | ---------------------------------------------------------------- | -------------------------------------------------------------------------- |
| **Read-Only Access** | `provisioning.repositories:read`<br>`provisioning.settings:read` | View repository configurations<br>View Git Sync settings (required for UI) |

`Viewers` can access resources based on the folder/dashboard assignments:

- `dashboards:read` - On folders/dashboards where assigned Folder Viewer or Dashboard Viewer
- `folders:read` - On folders where assigned Folder Viewer

## None role

The `None` basic role, also called **No basic role** in the UI, doesn't have any Git Sync permissions by default, as it doesn't inherit the default permissions of Viewer, Editor, or Admin. Without explicit grants, as a `None` user you can't read Git Sync settings or repository configurations, configure repositories, submit jobs, or read and modify provisioned dashboards and folders. In any case, you can use RBAC to assign specific permissions to your `None` users.

- **Resource access:** Refer to [RBAC for dashboards and folders](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#rbac-for-dashboards-and-folders).
- **Job access:** Refer to [Job actions and required permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#job-actions-and-required-permissions).
- **Repository subresource access:** Refer to [Repository subresource access](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#repository-subresource-access).
