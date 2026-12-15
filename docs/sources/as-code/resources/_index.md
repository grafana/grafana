---
description: Learn how the Grafana platform is organized, what a Grafana resource is, and how as code tools work with resources.
keywords:
  - as code
  - as-code
  - resources
  - entities
  - architecture
  - managed resources
  - provisioned resources
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Resources in Grafana
menuTitle: Resources in Grafana
weight: 50
canonical: https://grafana.com/docs/grafana/latest/as-code/resources/
---

# Resources in Grafana

Every as code tool, from Git Sync to Terraform, works with the same building blocks: Grafana resources.
This section explains how the Grafana platform is organized, what a resource is, how as code tools provision and manage resources, and how Grafana keeps track of the tool behind each one.

## How the Grafana platform is organized

Grafana doesn't store most of your telemetry. It connects to the systems that produce and store it, and gives you one place to query, visualize, and act on that data.

- **Instance:** A Grafana server, either one you run yourself with Grafana OSS or Grafana Enterprise, or the Grafana instance in a Grafana Cloud stack.
- **Namespace:** The boundary that isolates resources inside an instance. In Grafana OSS and Grafana Enterprise, each organization is a namespace. In Grafana Cloud, each stack is a namespace.
- **Data sources:** Connections to the systems that store your metrics, logs, traces, and profiles, such as Prometheus, Loki, Tempo, or a cloud provider.
- **Plugins:** Extensions that add data sources, visualizations, and apps to an instance.
- **Resources:** The objects you create in an instance to work with your data, such as dashboards, folders, and alert rules.

Grafana exposes resources through a common API at `/apis`, so every resource type is read, written, and versioned the same way.
For the API itself, refer to [API structure in Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).

## What is a resource in Grafana

Observability platforms commonly model the things you monitor as _entities_: a service, a host, a container, a database, or a cloud account that gives you data. Each entity has a unique identity, a type, metadata that describes it, and relationships to other entities, so you can find it, group it, and follow its dependencies. In Grafana Cloud, [Knowledge Graph](https://grafana.com/docs/grafana-cloud/platform/knowledge-graph/) uses this model for the services and infrastructure that send you telemetry.

A Grafana resource applies the same model to the objects that let you work with your data. Because every resource shares the same data structure, an as code tool can store it as a file, compare it with what's running in Grafana, and apply changes the same way for any resource type.

### Resource definitions

A resource's _definition_ is the full description of the resource in JSON or YAML. For example, for a dashboard the definition is the dashboard JSON, including its title, panels, queries, and variables.

The following example shows the definition of a dashboard in YAML:

```yaml
apiVersion: dashboard.grafana.app/v1
kind: Dashboard
metadata:
  name: production-overview
  namespace: default
  annotations:
    grafana.app/folder: platform-team
spec:
  title: Production overview
  panels: []
```

Every definition has the same fields:

- **`apiVersion`:** The API group and version of the resource type, such as `dashboard.grafana.app/v1`.
- **`kind`:** The resource type, such as `Dashboard` or `Folder`.
- **`metadata`:** The information that identifies the resource, such as its `name` and `namespace`, and the annotations that Grafana and as code tools add to it.
- **`spec`:** The content of the resource. Its fields depend on the resource type.

For a full description of each field, refer to [Understand the components](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/#understand-the-components) in the HTTP API documentation.

The same definition can exist in two places:

- **In Grafana:** The copy that Grafana stores and shows in the UI.
- **Outside Grafana:** A file that you write or export, such as a dashboard JSON file in a Git repository or a Terraform configuration.

The definition outside Grafana can be the source that an as code tool uses to provision or manage the resource, as described in [Provisioned and managed resources](#provisioned-and-managed-resources).
Some as code tools keep Grafana in sync with the file, and Grafana records which file the resource comes from. To learn which tools do this, refer to [Use the resource definition file](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/resources/manage-resources/#use-the-resource-definition-file).

### Provisioned and managed resources

You can create a resource in the Grafana UI, or use an as code tool to create it for you from a _source_, such as a resource definition file in a Git repository, a Terraform configuration, or a Kubernetes manifest.
Depending on what the tool does after it creates the resource, the resource is provisioned or managed:

- **Provisioned:** The tool creates the resource in Grafana based on the source, and the resource is _provisioned by_ that tool. Provisioning tells you where the resource comes from, but not whether the tool keeps it in sync afterward.
- **Managed:** The tool keeps the resource in Grafana in sync with the source, and the resource is _managed by_ that tool. When the source changes, the tool updates the resource in Grafana, and when you save a change to the resource in Grafana, the tool changes the source to match.

For example, you can run a CLI such as `gcx` once to create a dashboard, or run it in a CI pipeline that applies the files in your Git repository every time they change.
Grafana can't tell which one you do, so in both cases the dashboard is provisioned by `gcx`.
Git Sync, on the other hand, manages resources: when the repository changes, Git Sync updates the resources in Grafana, and when you save a dashboard in Grafana, Git Sync commits the change to the repository.

Grafana records the tool behind each resource, and uses this information to decide whether you can change the resource in the UI.
For what each tool records and allows, refer to [Work with managed resources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/resources/manage-resources/).

## Next steps

Now that you know what a resource is, learn how to manage resources with as code tools:

- [Work with managed resources](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/resources/manage-resources/)
- [Introduction to Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/)
- [Provision Grafana resources with Terraform](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/terraform/)
- [Provision resources on-prem](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/)
- [API structure in Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/)
