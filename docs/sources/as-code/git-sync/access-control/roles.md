---
description: Learn how Grafana assigns Git Sync permissions to the Admin, Editor, Viewer, and None roles by default, and what users with each role can do in Git Sync.
keywords:
  - git sync
  - permissions
  - roles
  - rbac
  - fixed roles
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Manage Git Sync access with org roles
menuTitle: Git Sync access roles
weight: 100
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/roles/
---

# Manage Git Sync access with org roles

Every Grafana user has a basic role in each organization: `Admin`, `Editor`, `Viewer`, or `None`. Git Sync uses these roles to decide who can set up repositories, run jobs, and work with provisioned resources. This page explains how Grafana assigns Git Sync permissions to each basic role by default, and what users with each role can do.

## Role summary

The following table summarizes what each basic role can do in Git Sync by default:

| Role   | What the role can do in Git Sync                                                                                                                                                                      |
| ------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Admin  | Set up and manage repositories and connections, and run every job, including manual syncs, push (export), migrate, and orphaned resource cleanup.                                                     |
| Editor | Create, edit, and delete the provisioned dashboards and folders they have access to, save those changes to Git, and run delete, move, and fix folder metadata jobs when the repository allows writes. |
| Viewer | View the provisioned dashboards and folders they have access to, and read Git Sync settings and repository configurations.                                                                            |
| None   | Nothing, unless you grant specific permissions with role-based access control (RBAC).                                                                                                                 |

What users can do with a specific dashboard or folder also depends on their folder-level and dashboard-level permissions. Refer to [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/) for more information.

## How Git Sync permissions are assigned by default

Grafana assigns Git Sync permissions to users through their basic role, in three steps:

1. **Users get a basic role:** Each user has a basic role in each organization. In Grafana OSS and Grafana Enterprise, new users get the `Viewer` role by default. You can change this default with the [`auto_assign_org_role`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#auto_assign_org_role) configuration option.
1. **Basic roles inherit permissions:** Each basic role includes the permissions of the roles below it. The `Editor` role includes all `Viewer` permissions, and the `Admin` role includes all `Editor` permissions. The `None` role doesn't inherit any permissions. Refer to [Basic roles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/#basic-roles) for more information.
1. **Git Sync grants fixed roles to basic roles:** Git Sync registers a set of fixed roles in the **Provisioning** group, and grants each one to a basic role. Users receive the permissions of every fixed role granted to their basic role, or to a role below it.

The following table lists the Git Sync fixed roles, the basic role that each one is granted to, and what its permissions allow:

| Fixed role                               | Granted to | Permissions                                                                                                                                       | What this allows                                                                                                                        |
| ---------------------------------------- | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| `fixed:provisioning.settings:reader`     | Viewer     | `provisioning.settings:read`                                                                                                                      | View Git Sync system settings, which the UI needs to display properly                                                                   |
| `fixed:provisioning.repositories:reader` | Viewer     | `provisioning.repositories:read`                                                                                                                  | View repository configurations                                                                                                          |
| `fixed:provisioning.jobs:reader`         | Editor     | `provisioning.jobs:read`                                                                                                                          | View sync jobs                                                                                                                          |
| `fixed:provisioning.jobs:writer`         | Editor     | `provisioning.jobs:create`<br>`provisioning.jobs:read`<br>`provisioning.jobs:write`<br>`provisioning.jobs:delete`                                 | Create jobs<br>View sync jobs<br>Update job metadata<br>Cancel or delete sync jobs                                                      |
| `fixed:provisioning.repositories:writer` | Admin      | `provisioning.repositories:create`<br>`provisioning.repositories:read`<br>`provisioning.repositories:write`<br>`provisioning.repositories:delete` | Create new repositories<br>View repository configurations<br>Update repository settings (branch, path, interval)<br>Delete repositories |
| `fixed:provisioning.connections:reader`  | Admin      | `provisioning.connections:read`                                                                                                                   | View connection details                                                                                                                 |
| `fixed:provisioning.connections:writer`  | Admin      | `provisioning.connections:create`<br>`provisioning.connections:read`<br>`provisioning.connections:write`<br>`provisioning.connections:delete`     | Create Git provider connections<br>View connection details<br>Update connection settings<br>Delete connections                          |
| `fixed:provisioning.historicjobs:reader` | Admin      | `provisioning.historicjobs:read`                                                                                                                  | List job history across all configured repositories                                                                                     |
| `fixed:provisioning.stats:reader`        | Admin      | `provisioning.stats:read`                                                                                                                         | View Git Sync statistics and metrics                                                                                                    |

Because of role inheritance, Viewers receive the Viewer fixed roles, Editors receive the Viewer and Editor fixed roles, and Admins receive all of them. The `provisioning.settings:read` permission doesn't let users modify settings or manage repositories.

If you use RBAC in Grafana Enterprise or Grafana Cloud, you can assign these fixed roles to users, teams, or service accounts directly, or combine their permissions in custom roles. Refer to [Fixed roles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/#fixed-roles) and [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/) for more information.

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

## Editor role

Editors don't need access to the Provisioning admin UI or to the repository configuration. At the organization level, Editors can view dashboard preview links in pull requests.

Folder permissions determine which provisioned folders Editors can work in. Refer to [Default folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/#default-folder-permissions) for what each folder permission allows. At the dashboard level, an Editor with the Dashboard Editor or Admin permission can edit a specific dashboard, even without edit access to its folder, and the changes sync to Git. With the Dashboard Viewer permission, an Editor can only view that dashboard.

In RBAC terms, these assignments give Editors the following resource permissions:

- **Dashboards:** `dashboards:create`, `dashboards:read`, `dashboards:write`, and `dashboards:delete`, on folders and dashboards where they're assigned Folder Editor or Dashboard Editor.
- **Folders:** `folders:create`, `folders:read`, `folders:write`, and `folders:delete`, on folders where they're assigned Folder Editor.

{{< admonition type="note" >}}
The `provisioning.jobs:create` permission lets Editors create jobs, subject to the relevant `dashboards:*` and `folders:*` permissions. However, **only Admins can trigger a manual sync (pull from Git), push (export), migrate, and orphaned resource cleanup**, because these jobs also require the `provisioning.repositories:write` permission. Editors can save their own changes through the files API, but they can't run these jobs. Refer to [Job actions and required permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#job-actions-and-required-permissions) for more information.
{{< /admonition >}}

## Viewer role

At the organization level, Viewers can view dashboard preview links in pull requests.

Folder permissions determine which provisioned folders Viewers can see. Refer to [Default folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/#default-folder-permissions) for what each folder permission allows. At the dashboard level, a Viewer with the Dashboard Viewer permission can view a specific dashboard, even without access to its folder.

In RBAC terms, these assignments give Viewers the following resource permissions:

- **Dashboards:** `dashboards:read`, on folders and dashboards where they're assigned Folder Viewer or Dashboard Viewer.
- **Folders:** `folders:read`, on folders where they're assigned Folder Viewer.

## None role

The `None` basic role is called **No basic role** in the UI. Without explicit grants, `None` users can't read Git Sync settings or repository configurations, configure repositories, submit jobs, or read and modify provisioned dashboards and folders.

You can use RBAC to assign specific permissions to `None` users:

- **Resource access:** Refer to [RBAC for dashboards and folders](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#rbac-for-dashboards-and-folders).
- **Job access:** Refer to [Job actions and required permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#job-actions-and-required-permissions).
- **Repository subresource access:** Refer to [Repository subresource access](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/#repository-subresource-access).

## Next steps

To continue configuring Git Sync access control, refer to the following documents:

- [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/)
- [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/)
