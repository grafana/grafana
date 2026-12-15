---
description: Reference for Git Sync fine-grained access control (RBAC), including the permissions required for provisioned resources, jobs, and repository subresources.
keywords:
  - git sync
  - permissions
  - rbac
  - jobs
  - access control
labels:
  products:
    - enterprise
    - cloud
title: Git Sync RBAC reference
menuTitle: RBAC reference
weight: 300
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/rbac-reference/
---

# Git Sync RBAC reference

If you use Grafana Enterprise or Grafana Cloud with role-based access control (RBAC) enabled, Git Sync provides fine-grained permissions that give you more granular control over Git Sync operations. You can create custom roles that combine Git Sync permissions in different ways. Refer to [Role-based access control](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/) for instructions on creating and managing custom roles.

For the Git Sync permissions that each basic role receives by default, refer to [Manage Git Sync access with org roles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/roles/).

## RBAC for dashboards and folders

Provisioned dashboards and folders use the standard Grafana permission model. To modify provisioned resources, you need permissions on the dashboard and its folder. Refer to [Git Sync access control and security](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/) to learn how folder-level and dashboard-level permissions combine, and how changes sync to Git.

The following rules apply to Git Sync:

- **Resource permissions:** You need the standard `dashboards:*` and `folders:*` permissions to work with provisioned resources.
- **Configuration permissions:** To view the Git Sync configuration, users need the permissions of the Viewer fixed roles. Refer to [How Git Sync permissions are assigned by default](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/roles/#how-git-sync-permissions-are-assigned-by-default).
- **No repository permissions needed to edit:** You **don't** need repository write or delete permissions, or connection permissions, to edit dashboards.

## Job actions and required permissions

Git Sync operations run as jobs. You need the `provisioning.jobs:create` permission to create any job. Also, **some job actions are restricted to administrators** and require the `provisioning.repositories:write` permission. This restriction prevents Editors from triggering repository-wide operations, even though they have `provisioning.jobs:create`.

The following table lists the job actions, the permissions they require, and who can run them:

| Job action                          | Required permission                                                                                                                                                | Who can run it     |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------ |
| Push (export resources to Git)      | `provisioning.jobs:create`, `provisioning.repositories:write`, and read on all supported resource types                                                            | Admins only        |
| Migrate resources                   | `provisioning.jobs:create`, `provisioning.repositories:write`, read and create on all supported resource types, and delete depending on the sync target and branch | Admins only        |
| Manual sync (pull from Git)         | `provisioning.jobs:create` and `provisioning.repositories:write`                                                                                                   | Admins only        |
| Release / delete orphaned resources | `provisioning.jobs:create` and `provisioning.repositories:write`                                                                                                   | Admins only        |
| Delete resources                    | `provisioning.jobs:create` and delete on each targeted resource                                                                                                    | Editors and Admins |
| Move resources                      | `provisioning.jobs:create`, update on each moved resource, and create on the target folder                                                                         | Editors and Admins |
| Fix folder metadata                 | `provisioning.jobs:create`                                                                                                                                         | Editors and Admins |

Delete, move, and fix folder metadata jobs also need the repository's workflows to allow writes to the target branch, so they aren't available for read-only repositories. Fix folder metadata runs on the whole repository, not on a single folder.

## Repository subresource access

The repository API exposes several subresources, and each one requires a specific permission.

The `refs` subresource lists the repository's branches and commits. Two distinct flows need it:

- **Editors saving changes:** When an Editor saves changes, Grafana needs the branch list. Grafana authorizes this flow with `provisioning.jobs:create`.
- **Admins configuring a repository:** When an Admin or repository owner sets up or edits a repository and picks a target branch, Grafana updates the `Repository` resource. Grafana authorizes this flow with `provisioning.repositories:write`.

The `repositories` resource has no Editor tier: Grafana grants `repositories:read` to Viewer and above, while `write`, `create`, and `delete` are admin-only. For this reason, `refs` accepts either of these checks, and Viewers satisfy neither.

The following table shows the permission that each subresource requires:

| Subresource                               | Purpose                                    | Required permission                                                     | Who can access it       |
| ----------------------------------------- | ------------------------------------------ | ----------------------------------------------------------------------- | ----------------------- |
| `files`                                   | Read and write provisioned resource files  | Authenticated access, then standard `dashboards:*` / `folders:*` checks | All authenticated users |
| `refs`                                    | List repository branches and commits       | `provisioning.repositories:write` **or** `provisioning.jobs:create`     | Admins and Editors      |
| `resources`, `stats`, `history`, `status` | Repository management and inspection views | `provisioning.repositories:write`                                       | Admins only             |

For details on what the `files` endpoint allows when reading and listing files, refer to [Manage access to dashboard source code through the API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/#manage-access-to-dashboard-source-code-through-the-api).

{{< admonition type="note" >}}
The management and inspection views, `resources`, `stats`, `history`, and `status`, require `provisioning.repositories:write` rather than `repositories:read`, because the `repositories` resource has no admin-only read action. As a result, only users who can manage a repository can inspect its management views. Viewers and Editors can't access these views.
{{< /admonition >}}

### Repository statistics compared with namespace statistics

Two `GET` endpoints under `/apis/provisioning.grafana.app/v0alpha1/namespaces/{namespace}` report resource counts, with different scopes and permissions:

| Endpoint                        | Scope                                                                                | Required permission               |
| ------------------------------- | ------------------------------------------------------------------------------------ | --------------------------------- |
| `GET repositories/{name}/stats` | The named repository only                                                            | `provisioning.repositories:write` |
| `GET stats`                     | The whole namespace: every repository, the namespace totals, and unmanaged resources | `provisioning.stats:read`         |

`{name}` is the name of the `Repository` resource, which isn't the same as the name of the Git repository. Reading one repository's counts doesn't require `provisioning.stats:read`.

## Next steps

To continue configuring Git Sync access control, refer to the following documents:

- [Configure Git repository protection](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/)
- [Troubleshoot Git Sync permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/troubleshooting/)
