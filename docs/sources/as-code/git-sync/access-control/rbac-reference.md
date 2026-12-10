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
    - oss
    - cloud
title: Git Sync RBAC reference
menuTitle: RBAC reference
weight: 300
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/rbac-reference/
refs:
  rbac:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/account-management/authentication-and-permissions/access-control/
---

# Git Sync RBAC reference

If you're a Grafana Enterprise or Grafana Cloud user with RBAC enabled, Git Sync provides fine-grained permissions that allow more granular control over Git Sync operations. You can create custom roles that combine Git Sync permissions in different ways. Refer to [Role-Based Access Control](ref:rbac) documentation for instructions on creating and managing custom roles.

For the Git Sync permissions that each basic role receives by default, refer to [Git Sync roles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/roles/).

## RBAC for dashboards and folders

Provisioned dashboards and folders use the Grafana standard permission model. To modify provisioned resources, you will need permissions over your dashboard and folder. Refer to [Git Sync access control and security](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/) for how folder-level and dashboard-level permissions combine, and how changes sync to Git.

The following applies for Git Sync:

- You need standard `dashboards:*` and `folders:*` permissions to work with provisioned resources
- `Editors` and `Viewers` need `provisioning.settings:read` and `provisioning.repositories:read` to view Git Sync configuration
- You do **not** need repository write/delete or connection permissions to edit dashboards

## Job actions and required permissions

Git Sync operations run as jobs. You need the `provisioning.jobs:create` permission to create any job. Moreover, **some job actions are restricted to administrators** and require the `provisioning.repositories:write` permission. This prevents editors from triggering repository-wide operations even though they hold `provisioning.jobs:create`.

| Job action                          | Required permission                                                                                                                                                | Who can run it |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------- |
| Push (export resources to Git)      | `provisioning.jobs:create`, `provisioning.repositories:write`, and read on all supported resource types                                                            | Admins only    |
| Migrate resources                   | `provisioning.jobs:create`, `provisioning.repositories:write`, read and create on all supported resource types, and delete depending on the sync target and branch | Admins only    |
| Manual sync (pull from Git)         | `provisioning.jobs:create` and `provisioning.repositories:write`                                                                                                   | Admins only    |
| Release / delete orphaned resources | `provisioning.jobs:create` and `provisioning.repositories:write`                                                                                                   | Admins only    |

## Repository subresource access

The repository API exposes several subresources. The following table shows the permission each one is gated on.

The `refs` subresource lists the repository's branches and commits, and two distinct flows legitimately need it:

- **Editors pushing changes**: When an editor saves changes, Grafana needs the branch list. This is authorized with `provisioning.jobs:create`.
- **Admins configuring a repository**: When an admin or repository owner sets up or edits a repository and picks a target branch, Grafana updates the `Repository` resource info. This is authorized with `provisioning.repositories:write`.

Because the `repositories` resource has no Editor tier (`repositories:read` is granted to Viewer and above, while `write`, `create`, and `delete` are admin-only), `refs` accepts either of these checks, and viewers satisfy neither.

| Subresource                               | Purpose                                    | Required permission                                                     | Who can access it       |
| ----------------------------------------- | ------------------------------------------ | ----------------------------------------------------------------------- | ----------------------- |
| `files`                                   | Read and write provisioned resource files  | Authenticated access, then standard `dashboards:*` / `folders:*` checks | All authenticated users |
| `refs`                                    | List repository branches and commits       | `provisioning.repositories:write` **or** `provisioning.jobs:create`     | Admins and Editors      |
| `resources`, `stats`, `history`, `status` | Repository management and inspection views | `provisioning.repositories:write`                                       | Admins only             |

For details on what the `files` endpoint allows when reading and listing files, refer to [Manage access to dashboard source code via the API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/#manage-access-to-dashboard-source-code-via-the-api).

{{< admonition type="note" >}}
The management and inspection views (`resources`, `stats`, `history`, `status`) are gated on `provisioning.repositories:write` rather than `repositories:read`, because there's no admin-only read action on the `repositories` resource. As a result, only users who can manage a repository can inspect its management views; Viewers and Editors can't access these views.
{{< /admonition >}}

### Repository statistics compared with namespace statistics

Two endpoints under `/apis/provisioning.grafana.app/v0alpha1/namespaces/{namespace}` report resource counts, with different scopes and permissions:

| Endpoint                        | Scope                                                                                | Required permission               |
| ------------------------------- | ------------------------------------------------------------------------------------ | --------------------------------- |
| `GET repositories/{name}/stats` | The named repository only                                                            | `provisioning.repositories:write` |
| `GET stats`                     | The whole namespace: every repository, the namespace totals, and unmanaged resources | `provisioning.stats:read`         |

`{name}` is the name of the `Repository` resource, which isn't the same as the name of the Git repository. Reading one repository's counts doesn't need `provisioning.stats:read`.
