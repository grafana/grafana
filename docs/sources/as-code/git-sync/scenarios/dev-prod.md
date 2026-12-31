---
title: Git Sync for development and production environments
menuTitle: Across environments
description: Use separate Grafana instances for development and production with Git-controlled promotion
weight: 20
keywords:
  - git sync
  - deployment patterns
  - scenarios
  - multi-environment
  - promotion
labels:
  products:
    - enterprise
    - oss
    - cloud
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/scenarios/dev-prod/
aliases:
  - ../../observability-as-code/git-sync/scenarios/dev-prod/
  - ../../observability-as-code/provision-resources/git-sync-deployment-scenarios/dev-prod/
  - ../../provision-resources/git-sync-deployment-scenarios/dev-prod/
---

# Git Sync for development and production environments

Use separate Grafana instances for development and production. Each syncs with different Git locations to test dashboards before production.

Before you begin, ensure you have the following:

- A Git repository hosted on a [compatible Git provider](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/usage-limits/#compatible-git-providers).
- Two Grafana instances, one for development and one for production, that meet the [Git Sync setup prerequisites](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/).

## Use it for

Use this scenario in the following situations:

- **Staged deployments**: You need to test dashboard changes before production deployment.
- **Change control**: You require approvals before dashboards reach production.
- **Quality assurance**: You verify dashboard functionality in a non-production environment.
- **Risk mitigation**: You minimize the risk of breaking production dashboards.

## Architecture

In this scenario, each instance syncs a different path of the same branch:

```text
┌──────────────────────────────────────────────────────────────┐
│ GitHub Repository                                            │
│ Repository: your-org/grafana-manifests                       │
│ Branch: main                                                 │
│                                                              │
│ grafana-manifests/                                           │
│ ├── dev/                                                     │
│ │   ├── dashboard-new.json        ← Development dashboards   │
│ │   └── dashboard-test.json                                  │
│ │                                                            │
│ └── prod/                                                    │
│     ├── dashboard-stable.json     ← Production dashboards    │
│     └── dashboard-approved.json                              │
└──────────────────────────────────────────────────────────────┘
          ↕                                     ↕
   Git Sync (dev/)                       Git Sync (prod/)
          ↕                                     ↕
┌───────────────────────┐             ┌───────────────────────┐
│ Dev Grafana           │             │ Prod Grafana          │
│                       │             │                       │
│ Repository:           │             │ Repository:           │
│ - path: dev/          │             │ - path: prod/         │
│                       │             │                       │
│ Creates folder:       │             │ Creates folder:       │
│ "grafana-manifests"   │             │ "grafana-manifests"   │
└───────────────────────┘             └───────────────────────┘
```

## Repository structure

The following examples show how the dashboards appear in Git and in each Grafana instance.

**In Git:**

```text
your-org/grafana-manifests
├── dev/
│   ├── dashboard-new.json
│   └── dashboard-test.json
└── prod/
    ├── dashboard-stable.json
    └── dashboard-approved.json
```

**In Grafana Dashboards view:**

**Development instance:**

```text
Dashboards
└── 📁 grafana-manifests/
    ├── New Dashboard
    └── Test Dashboard
```

**Production instance:**

```text
Dashboards
└── 📁 grafana-manifests/
    ├── Stable Dashboard
    └── Approved Dashboard
```

- Both instances create a folder titled `grafana-manifests`, the display name of each instance's Repository resource.
- Each instance only shows dashboards from its configured path (`dev/` or `prod/`).
- Dashboards appear with their titles from the JSON files.

## Configuration parameters

Configure each instance with the following parameters.

**Development instance:**

- **Repository**: `your-org/grafana-manifests`
- **Branch**: `main`
- **Path**: `dev/`

**Production instance:**

- **Repository**: `your-org/grafana-manifests`
- **Branch**: `main`
- **Path**: `prod/`

## How it works

Dashboards move from development to production through Git:

1. Developers create and modify dashboards in development.
2. Git Sync commits changes to `dev/`.
3. You review changes in Git.
4. You promote approved dashboards from `dev/` to `prod/`.
5. Production syncs from `prod/`.
6. Production dashboards update.

## Alternative: Use branches

Instead of using different paths, you can configure instances to use different branches.

**Development instance:**

- **Repository**: `your-org/grafana-manifests`
- **Branch**: `develop`
- **Path**: `grafana/`

**Production instance:**

- **Repository**: `your-org/grafana-manifests`
- **Branch**: `main`
- **Path**: `grafana/`

With this approach:

- Development changes go to the `develop` branch.
- You use Git merge or pull request workflows to promote changes from `develop` to `main`.
- Production automatically syncs from the `main` branch.

## Alternative: Use separate repositories for stricter isolation

For stricter isolation, use completely separate repositories.

**Development instance:**

- **Repository**: `your-org/grafana-manifests-dev`
- **Branch**: `main`
- **Path**: `grafana/`

**Production instance:**

- **Repository**: `your-org/grafana-manifests-prod`
- **Branch**: `main`
- **Path**: `grafana/`

## Learn more

Refer to the following documents to learn more:

- [Testing sandboxes with Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/scenarios/testing-sandboxes/)
- [Git Sync key concepts](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/key-concepts/)
- [Set up Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/)
- [Configure Git repository protection](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/)
