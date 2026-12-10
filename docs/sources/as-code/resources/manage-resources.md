---
description: Find out which tool manages a resource, whether you can edit it in the Grafana UI, and how to move it to another tool.
keywords:
  - as code
  - as-code
  - provisioning
  - provisioned resources
  - git sync
  - terraform
  - kubectl
  - managed resources
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Work with managed resources
menuTitle: Work with managed resources
weight: 100
canonical: https://grafana.com/docs/grafana/latest/as-code/resources/manage-resources/
---

# Work with managed resources

When an as code tool, such as Git Sync or `gcx`, creates a resource in Grafana based on a source, it _provisions_ the resource. If the tool also keeps the resource in sync with the source afterward, it _manages_ the resource.
Grafana can't always tell the two apart: a CLI such as `gcx` might run once, or run in a CI pipeline that keeps Grafana in sync with a Git repository.
For more information on both concepts, refer to [Provisioned and managed resources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/resources/#provisioned-and-managed-resources).

Grafana records the tool behind provisioned and managed resources with the same annotations, so this page covers both. The Grafana UI calls both kinds of resources _provisioned_, for example in the _Cannot save provisioned dashboard_ message.

Use this page to find out how Grafana tracks these resources, which as code tool owns a resource, whether you can edit it in the Grafana UI, and how to release it from its tool or move it to another one. If you haven't chosen a tool yet, refer to [Overview of as code and provisioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/).

## How Grafana tracks managed resources

Grafana tracks managed resources with the following groups of annotations:

- **Manager:** `grafana.app/managedBy` and `grafana.app/managerId` record the tool that manages the resource and its instance.
- **Manager behavior:** `grafana.app/managerAllowsEdits` and `grafana.app/managerSuspended` control whether others can edit the resource and whether the manager pauses its updates.
- **Source:** `grafana.app/sourcePath`, `grafana.app/sourceChecksum`, and `grafana.app/sourceTimestamp` record the file the resource definition comes from.

For the values and details of each annotation, refer to [Annotations reference](#annotations-reference).

## Identify a managed resource

Grafana treats a resource that carries both `grafana.app/managedBy` and `grafana.app/managerId` as _managed_, and uses the record to decide whether you can change the resource in the UI and whether to reconcile it with an external source. Grafana derives most of these annotations, so before you set them by hand, understand how each tool uses them.

The following table summarizes the available as code tools, who sets the annotations for managed resources, the resource manager (`grafana.app/managedBy`) they use, the resource manager's instance (`grafana.app/managerId`), and whether Grafana records the resource's definition source file.

| Tool                                                                                                                   | Annotations set by | Resource manager            | Instance                | Resource definition |
| ---------------------------------------------------------------------------------------------------------------------- | ------------------ | --------------------------- | ----------------------- | ------------------- |
| [Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/)                                       | Grafana            | `repo`                      | The repository name     | Yes                 |
| [On-prem file provisioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/)           | Grafana            | `repo`                      | The repository name     | Yes                 |
| [Terraform](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/terraform/)                                     | Caller             | `terraform`                 | The provider identifier | No                  |
| Kubernetes manifests                                                                                                   | Caller             | `kubectl`                   | The identifier you set  | No                  |
| Plugins                                                                                                                | Grafana            | `plugin`                    | The plugin identifier   | No                  |
| Grafana, for resources it owns itself, such as fixed roles                                                             | Grafana            | `grafana`                   | The resource name       | No                  |
| [`bootstrap_path`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#bootstrap_path) | Grafana            | `file-provisioning`         | `bootstrap`             | No                  |
| [Classic file provisioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/provisioning)            | Grafana            | `classic-file-provisioning` | The provisioner name    | Yes                 |

## Who is the resource manager

**Grafana automatically sets the resource manager for most as code tools such as Git Sync.**

On-prem file provisioning uses the same `Repository` resource as Git Sync with the type set to `local`, which is why both use `repo` as the resource manager.

Classic file provisioning is the older configuration-file mechanism and is unrelated to it, despite the similar name. `classic-file-provisioning`, `classic-api-provisioning`, and `classic-converted-prometheus` are deprecated and exist for migration only. The last two mark resources from the legacy Alerting provisioning HTTP API and the Alerting Convert Prometheus API, and record no manager identity because neither records the tool that made the call.

`bootstrap_path` marks only the `Repository` resource that the setting configures, so you can't edit that configuration in the UI. The dashboards and folders it provisions are managed by that repository and stay editable.

### Set the resource manager yourself

If you're using Terraform and `kubectl` you need to set the resource manager yourself. Grafana reads the annotations and enforces them, but doesn't reconcile the resource against your manifest or state file.

```yaml
apiVersion: dashboard.grafana.app/v1
kind: Dashboard
metadata:
  name: my-dashboard
  annotations:
    grafana.app/managedBy: kubectl
    grafana.app/managerId: my-cluster
spec:
  title: My dashboard
```

Replace _`my-cluster`_ with an identifier for the tool or cluster that owns the resource, and keep it stable, because you can't change it later.
The Grafana CLI, `gcx`, also pushes as `kubectl`, because it has no manager kind of its own yet.

Grafana derives every other value, and rejects a write that sets `classic-file-provisioning` from anything but the file provisioner.

### Release a resource from its manager

If you remove the manager annotations, the resource returns to normal UI management. Keep the following in mind:

- **Remove it from the tool, not from Grafana, whenever you can.** A tool that still lists the resource recreates or overwrites it on the next run.
- **Releasing a repository-managed resource requires an administrator role.** Nothing releases orphaned resources for you, so only administrators can detach one by hand.
- **You can't hand a resource from one tool to another in place.** Grafana rejects a write that changes either annotation on an existing resource. Remove the manager annotations first, then write them again with the new values. The only exception is a Terraform provider migrating from a deprecated User-Agent identity to a stable one.

For alerting, you can only release rules that came from Terraform, `kubectl`, or the legacy provisioning API. Rules from a repository or classic file provisioning are owned by an external source of truth, so an in-Grafana write can't reset them.

## Use the resource definition file

The **Resource definition** column shows whether Grafana records the file that a resource's definition comes from.
For more information on resource definitions, refer to [Resource definitions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/resources/#resource-definitions).

- If the value is **Yes**, the tool reconciles Grafana with a file, such as a dashboard JSON file in a repository or on disk, and that file is the source of truth. Grafana stores the path to the file in `grafana.app/sourcePath`, a checksum of its contents in `grafana.app/sourceChecksum`, and the time it last changed in `grafana.app/sourceTimestamp`, so that it can tell which file the resource comes from and whether the file has changed. For more details, refer to [Source annotations](#source-annotations).
- If the value is **No**, Grafana doesn't record a source file. Terraform and `kubectl` keep their definitions in files, but they send Grafana only the resulting API request. Plugins and Grafana itself create the resource directly, and `bootstrap_path` doesn't track the file it reads at startup.

## Edit a managed resource

Grafana reads the `grafana.app/managerAllowsEdits` annotation to decide whether a requester other than the manager can change a resource.
Grafana only writes the annotation when it's `true`, so an absent annotation and `false` both mean no: only the resource manager can edit the resource.
In API responses that expose manager properties, such as search results, the same value appears as the `allowEdits` field.

| Manager                   | Edits in the UI                                                                                                                                                                                                                                 |
| ------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Git Sync                  | Allowed. Grafana sends the change to the repository as a commit.                                                                                                                                                                                |
| On-prem file provisioning | Allowed. Grafana writes the change back to the file.                                                                                                                                                                                            |
| Terraform, `kubectl`      | Allowed when the caller sets `grafana.app/managerAllowsEdits` to `true`.                                                                                                                                                                        |
| Classic file provisioning | Allowed when the provisioning configuration sets [`allowUiUpdates`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/provisioning/#make-changes-to-a-provisioned-dashboard) to `true`, which Grafana stores as the annotation. |
| Plugins, Grafana          | Not allowed.                                                                                                                                                                                                                                    |

An edit that the manager doesn't allow fails with a _Cannot save provisioned dashboard_ message.

{{< admonition type="caution" >}}
Allowing edits doesn't make a change permanent. Where a manager reconciles from a source, that source stays authoritative and the next reconciliation overwrites what you saved in the UI.
{{< /admonition >}}

## Alerting provenance

Alerting resources also keep the older `grafana.com/provenance` annotation populated for tools that don't read manager properties yet. It's a coarser view, so several managers collapse onto one value:

| Manager                                         | `grafana.com/provenance` |
| ----------------------------------------------- | ------------------------ |
| Terraform, `kubectl`, legacy provisioning API   | `api`                    |
| Git Sync, on-prem and classic file provisioning | `file`                   |
| Convert Prometheus API                          | `converted_prometheus`   |

## Annotations reference

Managed resources carry annotations that record which manager owns the resource, where the resource manager is, where the resource definition comes from, and whether you can edit it outside that tool.
For the other annotations that Grafana resources carry, refer to [Annotations](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/#annotations) in the HTTP API documentation.

The reference covers the following annotations:

- [Manager annotations](#manager-annotations): `grafana.app/managedBy` and `grafana.app/managerId`
- [Manager behavior annotations](#manager-behavior-annotations): `grafana.app/managerAllowsEdits` and `grafana.app/managerSuspended`
- [Source annotations](#source-annotations): `grafana.app/sourcePath`, `grafana.app/sourceChecksum`, and `grafana.app/sourceTimestamp`
- [Deprecated repository annotations](#deprecated-repository-annotations): `grafana.app/repoName`, `grafana.app/repoPath`, `grafana.app/repoHash`, and `grafana.app/repoTimestamp`

### Manager annotations

Use the following annotations to identify the manager of a resource:

| Annotation              | Description                                                                                                                                                                     |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `grafana.app/managedBy` | The kind of tool that manages the resource. Refer to [Resource manager values](#resource-manager-values) for the available values.                                              |
| `grafana.app/managerId` | The instance of that tool. For Git Sync, this is the name of the repository resource. For Terraform, this is the provider identifier, for example `grafana-terraform-provider`. |

{{< admonition type="important" >}}

A `grafana.app/managedBy` annotation on its own doesn't mark a resource as managed. **Grafana treats a resource as managed only when `grafana.app/managerId` holds a non-empty value.**

{{< /admonition >}}

#### Resource manager values

The `grafana.app/managedBy` annotation accepts the following values:

| Value               | Description                                                                                                                             |
| ------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| `repo`              | A repository manages the resource, either Git Sync or on-prem file provisioning, and `grafana.app/managerId` holds the repository name. |
| `terraform`         | A Terraform provider manages the resource.                                                                                              |
| `kubectl`           | A Kubernetes manifest applied with `kubectl` manages the resource.                                                                      |
| `plugin`            | A plugin manages the resource.                                                                                                          |
| `grafana`           | Grafana manages the resource itself.                                                                                                    |
| `file-provisioning` | A file the instance was started with configures the resource, such as the repository that `bootstrap_path` registers.                   |

You can only manually set `terraform` and `kubectl`. Grafana derives the rest, and rejects a write that sets `classic-file-provisioning` from any caller but the file provisioner.

Grafana also sets the deprecated `classic-file-provisioning`, `classic-api-provisioning`, and `classic-converted-prometheus` values on resources from legacy provisioning: classic file provisioning, the legacy Alerting provisioning HTTP API, and the Alerting Convert Prometheus API. They exist for migration only, and new resources use one of the values in the preceding table.

### Manager behavior annotations

Use the following annotations to control what others can do with a managed resource, and what the manager does with it:

| Annotation                       | Description                                                                                                                                                                          |
| -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `grafana.app/managerAllowsEdits` | When `true`, requesters other than the manager can edit the resource. When the annotation is absent or set to `false`, Grafana treats the resource as read-only outside its manager. |
| `grafana.app/managerSuspended`   | When `true`, the manager skips updates to the resource. Use it to pause reconciliation without removing the manager.                                                                 |

For how each tool sets `grafana.app/managerAllowsEdits`, refer to [Edit a managed resource](#edit-a-managed-resource).

### Source annotations

Some as code tools, such as Git Sync, keep Grafana in sync with the resource definition file, which is the source of truth. Grafana records which file the provisioned resource comes from, along with other information, in the following annotations:

| Annotation                    | Description                                                                                       |
| ----------------------------- | ------------------------------------------------------------------------------------------------- |
| `grafana.app/sourcePath`      | The path to the resource definition in the source, for example `dashboards/my-dashboard.json`.    |
| `grafana.app/sourceChecksum`  | The checksum of the resource definition in the source, such as a Git commit hash.                 |
| `grafana.app/sourceTimestamp` | The time the resource definition last changed in the source, as a Unix timestamp in milliseconds. |

### Deprecated repository annotations

Earlier versions of Grafana recorded Git Sync ownership with the following annotations. Grafana still reads them, but it writes the manager and source annotations instead:

| Deprecated annotation       | Replacement                                                         |
| --------------------------- | ------------------------------------------------------------------- |
| `grafana.app/repoName`      | `grafana.app/managerId`, with `grafana.app/managedBy` set to `repo` |
| `grafana.app/repoPath`      | `grafana.app/sourcePath`                                            |
| `grafana.app/repoHash`      | `grafana.app/sourceChecksum`                                        |
| `grafana.app/repoTimestamp` | `grafana.app/sourceTimestamp`                                       |
