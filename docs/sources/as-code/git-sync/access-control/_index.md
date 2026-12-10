---
description: Learn how Git Sync access control works in Grafana and at your Git provider, and how Grafana permissions apply to provisioned resources.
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

Git Sync stores your dashboards as code in a Git repository, so you control access to them in two places: in Grafana and at your Git provider. This page explains how the two permission layers work together and how Grafana permissions apply to provisioned resources.

## Permission layers

For Git Sync to work correctly, you need to configure permissions at two layers:

- **Grafana level:** Grafana permissions control repository management and access to provisioned resources. The rest of this page, and the pages about roles, folder permissions, and RBAC, cover this layer.
- **Git provider level:** Git provider permissions protect your repository. After you configure your Grafana permissions, set up the appropriate permissions at your Git provider to write changes. Repository protection settings control write access, branch protection rules, and code review requirements. Refer to [Configure Git repository protection](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/) for more information.

## Grafana role-based permissions

Git Sync uses the standard Grafana role-based permission model, which has three levels:

1. **Organization level:** The default permissions of the `Admin`, `Editor`, or `Viewer` role. Refer to [Roles and permissions](ref:roles-and-permissions) for more information.
1. **Folder level:** Folder permissions also apply to all dashboards in the folder. Refer to [Folder permissions](ref:manage-folder-permissions) for more information.
1. **Dashboard level:** Dashboard permissions apply to a single dashboard. Refer to [Dashboard permissions](ref:manage-dashboard-permissions) for more information.

{{< admonition type="note" >}}

Permissions are additive: dashboard-level permissions can grant more access than folder-level permissions, but they can't restrict them.

{{< /admonition >}}

The following rules apply to Git Sync:

- **Permissions don't sync:** You manage folder and dashboard permissions in Grafana only, and they don't sync to Git. Configure permissions separately in each Grafana instance that uses the repository.
- **Dashboard changes sync to Git:** When users with the appropriate dashboard or folder permissions modify dashboard content, the changes sync to Git. Depending on the repository's workflow settings, Git Sync commits them directly to the configured branch or saves them to a new branch so you can open a pull request.
- **Folder changes sync to Git:** When you create, rename, or delete folders, the changes sync to Git.

To learn what each basic role can do in Git Sync, refer to [Git Sync roles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/roles/).

## Explore Git Sync access control

Refer to the following documents to learn more about Git Sync access control and security:

{{< section withDescriptions="true" >}}
