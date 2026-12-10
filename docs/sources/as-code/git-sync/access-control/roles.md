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

This page describes what users with each Grafana basic role can do in Git Sync when you apply organization-level permissions.

Knowing which permissions each basic role receives helps you create custom roles and understand exactly what access your users have. The tables on this page show the Git Sync permissions that Grafana grants to each role by default. To create custom roles with role-based access control (RBAC), refer to [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/).

{{< admonition type="note" >}}
Grafana grants the `provisioning.settings:read` permission to all roles, Viewer and above. This permission lets users view Git Sync system settings, which the UI needs to display properly. It doesn't let users modify settings or manage repositories.
{{< /admonition >}}

## Admin role

In Grafana OSS and Grafana Enterprise, you need the `Admin` role to set up and manage Git Sync repositories and connections. In Grafana Cloud, the equivalent role is **Grafana Cloud Admin** or **Admin** at the organization level.

As an Admin, you can do the following:

- **Configure repositories:** Configure new Git Sync repositories and connections.
- **Update repositories:** Update repository settings, such as the URL, branch, path, sync interval, and webhook configuration.
- **Delete repositories:** Delete repository connections.
- **Manage credentials:** Manage authentication credentials and Git provider connections.
- **Sync manually:** Trigger sync operations, which pull from Git, manually.
- **Monitor Git Sync:** View sync status, logs, and statistics.
- **Use the admin UI:** Access the Provisioning admin UI at **Administration > General > Provisioning**.

Users with the `Admin` role receive full access to Git Sync infrastructure:

| Permission category        | Specific permissions                                                                                                                              | What this allows                                                                                                                        |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| **Repositories**           | `provisioning.repositories:create`<br>`provisioning.repositories:read`<br>`provisioning.repositories:write`<br>`provisioning.repositories:delete` | Create new repositories<br>View repository configurations<br>Update repository settings (branch, path, interval)<br>Delete repositories |
| **Connections**            | `provisioning.connections:create`<br>`provisioning.connections:read`<br>`provisioning.connections:write`<br>`provisioning.connections:delete`     | Create Git provider connections<br>View connection details<br>Update connection settings<br>Delete connections                          |
| **Jobs**                   | `provisioning.jobs:create`<br>`provisioning.jobs:read`<br>`provisioning.jobs:write`<br>`provisioning.jobs:delete`                                 | Create jobs<br>View sync jobs<br>Modify sync job settings<br>Cancel or delete sync jobs                                                 |
| **History and monitoring** | `provisioning.historicjobs:read`<br>`provisioning.stats:read`                                                                                     | View sync job history<br>View Git Sync statistics and metrics                                                                           |
| **Settings**               | `provisioning.settings:read`                                                                                                                      | View Git Sync system settings                                                                                                           |

## Editor role

Users with the `Editor` role can work with provisioned dashboards and folders. Their specific capabilities depend on the folder-level and dashboard-level permissions you assign to them.

At the organization level, Editors can view dashboard preview links in pull requests.

Editors' **resource access** depends on their folder and dashboard permissions:

- **Folder Editor or Admin:** Editors can create, edit, and delete dashboards in the folder, and create subfolders. Their changes sync to Git.
- **Folder Viewer:** Editors can only view dashboards in the folder.
- **Dashboard Editor or Admin:** Editors can edit specific dashboards, even without edit access to the folder. Their changes sync to Git.
- **Dashboard Viewer:** Editors can only view specific dashboards.

Editors don't need access to the Provisioning admin UI or to the repository configuration. Refer to [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/) and [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/) for more information.

Users with the `Editor` role can create and manage jobs, except admin-only jobs, but can't configure infrastructure:

| Permission category  | Specific permissions                                                                                              | What this allows                                                                        |
| -------------------- | ----------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| **Jobs**             | `provisioning.jobs:create`<br>`provisioning.jobs:read`<br>`provisioning.jobs:write`<br>`provisioning.jobs:delete` | Create jobs<br>View sync jobs<br>Modify sync job settings<br>Cancel or delete sync jobs |
| **Read-only access** | `provisioning.repositories:read`<br>`provisioning.settings:read`                                                  | View repository configurations<br>View Git Sync settings                                |

{{< admonition type="note" >}}
The `provisioning.jobs:create` permission lets Editors create jobs, subject to the relevant `dashboards:*` and `folders:*` permissions. However, **only Admins can trigger a manual sync (pull from Git), push (export), migrate, and orphaned resource cleanup**, because these jobs also require the `provisioning.repositories:write` permission. Editors can save their own changes through the files API, but they can't run these jobs. Refer to [Job actions and required permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#job-actions-and-required-permissions) for more information.
{{< /admonition >}}

Editors can access resources based on their folder and dashboard assignments:

- **Dashboards:** `dashboards:create`, `dashboards:read`, `dashboards:write`, and `dashboards:delete`, on folders and dashboards where they're assigned Folder Editor or Dashboard Editor.
- **Folders:** `folders:create`, `folders:read`, `folders:write`, and `folders:delete`, on folders where they're assigned Folder Editor.

## Viewer role

Users with the `Viewer` role can view provisioned resources. Their access to specific dashboards and folders depends on the permissions you assign to them.

At the organization level, Viewers can do the following:

- **Read settings:** Read Git Sync settings, through the `provisioning.settings:read` permission.
- **View previews:** View dashboard preview links in pull requests.

Viewers' **resource access** depends on their folder and dashboard permissions:

- **Folder Viewer:** Viewers can view all dashboards and subfolders in the folder.
- **Dashboard Viewer:** Viewers can view specific dashboards, even if they don't have access to the folder.
- **No edit access:** Viewers can't edit dashboards or manage Git Sync repositories.

Users with the `Viewer` role have read-only access to Git Sync:

| Permission category  | Specific permissions                                             | What this allows                                                               |
| -------------------- | ---------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| **Read-only access** | `provisioning.repositories:read`<br>`provisioning.settings:read` | View repository configurations<br>View Git Sync settings (required for the UI) |

Viewers can access resources based on their folder and dashboard assignments:

- **Dashboards:** `dashboards:read`, on folders and dashboards where they're assigned Folder Viewer or Dashboard Viewer.
- **Folders:** `folders:read`, on folders where they're assigned Folder Viewer.

## None role

The `None` basic role, called **No basic role** in the UI, doesn't have any Git Sync permissions by default, because it doesn't inherit the default permissions of the Viewer, Editor, or Admin roles. Without explicit grants, `None` users can't read Git Sync settings or repository configurations, configure repositories, submit jobs, or read and modify provisioned dashboards and folders. You can use RBAC to assign specific permissions to `None` users:

- **Resource access:** Refer to [RBAC for dashboards and folders](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#rbac-for-dashboards-and-folders).
- **Job access:** Refer to [Job actions and required permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#job-actions-and-required-permissions).
- **Repository subresource access:** Refer to [Repository subresource access](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#repository-subresource-access).

## Next steps

To continue configuring Git Sync access control, refer to the following documents:

- [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/)
- [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/)
