---
description: Learn about permissions and access control for Git Sync, including required Grafana roles and repository permissions.
keywords:
  - git sync
  - permissions
  - access control
  - rbac
  - roles
  - security
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Git Sync access control and security
menuTitle: Access control and security
weight: 700
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/
aliases:
  - ../observability-as-code/git-sync/permissions-grafana/
  - ../../observability-as-code/git-sync/gitsync-permissions/
  - ./permissions-grafana/
refs:
  roles-and-permissions:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/account-management/authentication-and-permissions/cloud-roles/
  manage-dashboard-permissions:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/dashboards/manage-dashboards/#manage-dashboard-permissions
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/visualizations/dashboards/manage-dashboards/#manage-dashboard-permissions
  manage-folder-permissions:
    - pattern: /docs/grafana/
      destination: /docs/grafana/<GRAFANA_VERSION>/dashboards/manage-dashboards/#folder-permissions
    - pattern: /docs/grafana-cloud/
      destination: /docs/grafana-cloud/visualizations/dashboards/manage-dashboards/#folder-permissions
---

# Git Sync access control and security

For Git Sync to work correctly you need to configure permissions at two layers:

- At the Grafana level, for repository management and resource access. The rest of this page and the pages about roles, folder permissions, and RBAC cover this layer.
- At your Git provider level, to protect your repository. After you've configured your Grafana permissions, set up the appropriate permissions at your Git provider to write changes. Repository protection settings control write access, branch protection rules, and code review requirements. Refer to [Configure Git repository protection](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/) for more information.

## Grafana role-based permissions

Git Sync integrates with the Grafana standard role-based permission model, which has three levels:

1. **Organization-level:** Default permissions of the `Admin`, `Editor`, or `Viewer` role. Refer to [Roles and permissions](ref:roles-and-permissions) for more details.
2. **Folder-level:** They also apply to all dashboards within it. Refer to [Folder permissions](ref:manage-folder-permissions) for more details.
3. **Dashboard-level:** Refer to [Dashboard permissions](ref:manage-dashboard-permissions) for more details.

{{< admonition type="note" >}}

Permissions are additive: dashboard-level permissions can grant more access than folder-level permissions, but can't restrict them.

{{< /admonition >}}

The following applies for Git Sync:

- **Permissions don't sync**: Folder and dashboard permissions are managed in Grafana only and don't sync to Git. You must configure permissions separately in each Grafana instance that uses the repository
- **Dashboard changes**: When users with appropriate dashboard or folder permissions modify dashboard content, those changes sync to Git. Depending on the repository's workflow settings, Git Sync commits them directly to the configured branch or saves them to a new branch so you can open a pull request
- **Folder structure**: Creating, renaming, or deleting folders syncs to Git

To learn what each basic role can do in Git Sync, refer to [Git Sync roles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/roles/).

## Explore Git Sync access control

Refer to the following documents to learn more about Git Sync access control and security:

{{< section withDescriptions="true" >}}
