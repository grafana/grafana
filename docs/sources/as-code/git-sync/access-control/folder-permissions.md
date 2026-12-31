---
description: Learn how folder and dashboard permissions work for Git Sync provisioned resources, and how to set them manually or with Terraform.
keywords:
  - git sync
  - permissions
  - folder permissions
  - terraform
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Manage resource access with folder permissions
menuTitle: Resource access with folder permissions
weight: 200
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/folder-permissions/
---

# Manage resource access with folder permissions

Folder-level role permissions determine who can view, edit, or delete provisioned resources. This page describes the default folder permissions that Git Sync assigns, and how to modify them manually or with Terraform.

Folder roles grant Grafana permissions, such as `dashboards:read`, `dashboards:write`, and `folders:create`. Grafana checks these permissions when users interact with provisioned resources through the Git Sync files endpoint. Dashboards in a provisioned folder inherit the folder's permissions.

## Default folder permissions

When Git Sync creates a top-level provisioned folder, such as the root folder of a `folder`-type repository, Grafana assigns these default permissions. Nested folders don't get their own permissions. They inherit the permissions of their parent folder:

| Grafana role | Folder permission |
| ------------ | ----------------- |
| Admin        | Admin             |
| Editor       | Editor            |
| Viewer       | Viewer            |

Each folder permission lets users do the following:

- **Folder-level Viewer:** Users can view dashboards and folders, but they can't create, edit, or delete resources.
- **Folder-level Editor:** Users have all Viewer permissions, and they can create, edit, and delete dashboards, create subfolders, and rename and delete the folder. When an Editor saves dashboard changes, Git Sync commits the changes to the configured branch or saves them to a new branch, depending on the repository's workflow settings.
- **Folder-level Admin:** Users have all Editor permissions, and they can modify folder permissions. Admins have full control over the folder and all its contents.

## Permissions for top-level resources

With the `folderless` or `instance` sync target, Git Sync places the resources at the root of the repository path at the top level of the Grafana folder tree. A top-level resource has no parent folder to inherit permissions from, so only the permissions set directly on it apply:

- **Top-level folders:** Git Sync assigns them the default permissions in the previous table when it creates them.
- **Top-level dashboards from Git:** Git Sync assigns the default permissions, `Editor` with **Edit** and `Viewer` with **View**, only if the dashboard file asks for them. Without the request, only `Admin` users can open the dashboard.
- **Top-level dashboards from Grafana:** When you save a new dashboard at the root of the repository from Grafana, Grafana asks for the default permissions, as it does for any new top-level dashboard, and Git Sync writes the request into the file.
- **Resources moved to the top level:** A folder or dashboard moved to the top level keeps only the permissions set directly on it and stops inheriting them from its previous folder. If people still need access, grant it explicitly.

To ask for the default permissions, add the `grafana.app/grant-permissions` annotation with the value `"default"` to the metadata of the dashboard file:

```json
{
  "apiVersion": "dashboard.grafana.app/v1",
  "kind": "Dashboard",
  "metadata": {
    "name": "<DASHBOARD_UID>",
    "annotations": {
      "grafana.app/grant-permissions": "default"
    }
  },
  "spec": {
    "title": "<DASHBOARD_TITLE>"
  }
}
```

Replace _`<DASHBOARD_UID>`_ with the dashboard UID and _`<DASHBOARD_TITLE>`_ with its title.

Keep the following in mind:

- **Creation only:** Git Sync applies the request when it creates the dashboard. Adding it to a dashboard that already exists doesn't change its permissions, so set them explicitly instead.
- **Resource format only:** Use the format with `apiVersion`, `kind`, and `metadata`. A classic dashboard JSON file has no metadata to hold the annotation.
- **Dashboards only:** Don't add the annotation to other resource types. The value must be the string `"default"`.
- **Kept in the file:** When you save the dashboard from Grafana, Git Sync keeps the annotation in the file, so every Grafana instance that syncs the repository applies the same request.

## Modify folder-level permissions

Grafana attaches folder permissions to a folder's **UID**, not to its path in the Git repository. Git Sync stores this UID in the `metadata.name` field of the folder's `_folder.json` metadata file. For the metadata file schema and why it exists, refer to [The Git Sync folder metadata file](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/use-git-sync/#the-git-sync-folder-metadata-file).

The repository's root folder is the exception. In a folder-type repository, the root folder's UID is the name of the `Repository` resource, and Git Sync doesn't read it from `_folder.json`. The root folder carries the default Editor and Viewer permissions, so use the `Repository` resource name when you target it, for example with Terraform.

Because permissions reference the folder UID, keep the following in mind:

- **Create the folders first:** A folder must exist in Grafana, and have a `_folder.json` file with a stable UID, before you can assign permissions to it. Let Git Sync create and sync the folders, then apply the permissions that reference the resulting UIDs. If you try to set a permission for a folder that hasn't synced yet, there's no UID to attach it to.
- **Permissions don't sync to Git:** You set permissions per Grafana instance. Every instance that syncs the same repository shares the same folder UIDs from `_folder.json`, so you can apply the same permission definitions to each instance.

{{< admonition type="note" >}}
To safely modify permissions, each provisioned folder must include a `_folder.json` metadata file with the folder's UID. Without this file, Grafana derives the folder's UID from its repository path, so you can lose folder permissions if you move the folder to a different path in the Git repository.

Grafana adds the metadata file automatically to folders you create from the Grafana UI. If your folder is missing the metadata file, the UI shows a warning with instructions on how to add it. Refer to [The Git Sync folder metadata file](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/use-git-sync/#the-git-sync-folder-metadata-file) for details about this file and why it exists.
{{< /admonition >}}

You can set folder permissions manually or as code. In both cases, apply them only after Git Sync has created the folders.

### Set permissions manually

You can set folder permissions in any of the following ways:

- **Grafana UI:** Navigate to the folder and select **Folder actions > Manage permissions** in the top right corner. Add or edit permissions for roles, teams, or users.
- **HTTP API:** Use the [Folder/Dashboard permissions API](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/api-legacy/dashboard_permissions/). Reference the folder by the UID stored in its `_folder.json` file.
- **RBAC in Grafana Enterprise and Grafana Cloud:** Use [role-based access control](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/access-control/) for fine-grained permission management.

### Set permissions with Terraform

You can manage folder permissions as code with the [Grafana Terraform provider](https://registry.terraform.io/providers/grafana/grafana/latest/docs). Because Git Sync creates the folders, not Terraform, reference each folder by the UID from its `_folder.json` file (the `metadata.name` value). Apply the permissions only after Git Sync has synced the folders, so the folder UIDs already exist.

Use [`grafana_folder_permission_item`](https://registry.terraform.io/providers/grafana/grafana/latest/docs/resources/folder_permission_item) to manage a single permission entry. This resource is additive, so it only manages the entries you declare and leaves other permissions untouched. The following example grants a team Edit permission and the Viewer role View permission on a provisioned folder:

```terraform
# The UID comes from the folder's _folder.json metadata file ("metadata.name").
locals {
  team_platform_folder_uid = "team-platform-abc123"
}

resource "grafana_folder_permission_item" "team_platform_editor" {
  folder_uid = local.team_platform_folder_uid
  team       = grafana_team.platform.id # an existing team
  permission = "Edit"
}

resource "grafana_folder_permission_item" "team_platform_viewer" {
  folder_uid = local.team_platform_folder_uid
  role       = "Viewer"
  permission = "View"
}
```

Alternatively, use [`grafana_folder_permission`](https://registry.terraform.io/providers/grafana/grafana/latest/docs/resources/folder_permission) to declare the full set of permissions for a folder in a single resource. This resource is authoritative: when you apply the configuration, Terraform removes any permission that isn't listed.

{{< admonition type="note" >}}
Don't manage these folders with the `grafana_folder` resource, because Git Sync owns them. To avoid hardcoding UIDs, read them from the `_folder.json` files in your repository, or look them up with a [`grafana_folder` data source](https://registry.terraform.io/providers/grafana/grafana/latest/docs/data-sources/folder).
{{< /admonition >}}

## Next steps

To continue configuring Git Sync access control, refer to the following documents:

- [Git Sync RBAC reference](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/rbac-reference/)
- [Troubleshoot Git Sync permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/troubleshooting/)
