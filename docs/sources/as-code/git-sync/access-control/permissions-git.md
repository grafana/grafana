---
description: Learn how to protect your Git repository and control who can read or write dashboard source code when using Git Sync.
keywords:
  - git sync
  - repository protection
  - repository access control
  - repository permissions
  - branch protection
  - security
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Configure Git repository protection
menuTitle: Git repository protection
weight: 400
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/permissions-git/
aliases:
  - ../../observability-as-code/git-sync/permissions-git/
  - ../permissions-git/
---

# Configure Git repository protection

This page describes how to configure permissions at your Git provider level to protect your repository. For the Grafana level, and for how the two layers work together, refer to [Git Sync access control and security](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/).

When you use Git Sync, Git Sync stores your dashboard configurations as code in a Git repository. You can configure Git repository protection to control who can access this source code and who can modify it. Repository protection works as an additional security layer after Grafana internal permissions.

## Required permissions at the Git provider level

Git Sync authentication credentials must have specific permissions at your Git provider:

- **Required for all configurations:** Read access to repository contents, and read access to branch information.
- **Required for writing changes:** Write access to create commits, read and write access to pull requests, and permission to push to feature branches so you can create pull requests.
- **Optional for instant synchronization:** Permission to create and manage webhooks.
- **Optional for branch protection validation on GitHub:** Read access to repository administration settings. Without it, the repository health check can't detect branch protection rules on the configured branch. To set this up for a GitHub App, refer to [Before you begin](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/).

Refer to the [Git Sync setup documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup) for detailed instructions on configuring authentication for your Git provider.

## Control access to the dashboard source code

You can access dashboard source code through two paths, each with its own protection mechanism:

- **Grafana files endpoint:** Users can view and edit dashboard source code through the Grafana files API endpoint. Use Grafana folder and dashboard permissions to control this access. Refer to [Manage access to dashboard source code through the API](#manage-access-to-dashboard-source-code-through-the-api) for more information.
- **Git repository:** Users with repository access can view and modify dashboard files directly in Git. You control repository permissions in your Git provider. Refer to [Control access to your Git repository](#control-access-to-your-git-repository) for more information.

Protect both access points to secure your dashboard configurations.

## Manage access to dashboard source code through the API

The Git Sync files endpoint lets users read and modify dashboard source code. Grafana folder and dashboard permissions determine what each user can do through this endpoint.

### View dashboard source code

You can read dashboard JSON content through the files endpoint if you have **Viewer** permission or higher on the dashboard or its parent folder.

Listing files doesn't depend on folder or dashboard permissions. It requires the `provisioning.repositories:read` permission, which the Viewer role and above have by default, and returns every file in the repository. You can only list files from the repository root.

### Edit dashboard source code

You can modify dashboard source code through the files endpoint if you have **Editor** or **Admin** permission on the dashboard or its parent folder. With this permission, you can do the following:

- **Create:** Create new dashboard files.
- **Update:** Update existing dashboard content.
- **Delete:** Delete dashboards.
- **Reorganize:** Modify the folder structure.

When you save changes through this endpoint, Git Sync commits those changes to the configured branch or saves them to a new branch, depending on the repository's workflow settings. Git repository permissions still apply.

For detailed information about configuring folder and dashboard permissions in Grafana, refer to [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/).

## Control access to your Git repository

Access control at the Git provider level determines who can view and modify your dashboard source code. Configure repository access based on your security and compliance requirements.

### Read access (repository visibility)

Read access controls who can view the dashboard source code stored in your repository. This includes dashboard JSON files, the folder structure, and any other files in the repository:

- **Public repositories:** Anyone can view the repository contents, including dashboard configurations and any data or queries they contain. Only use public repositories if your dashboards contain no sensitive information.
- **Private repositories:** Only authorized users can view repository contents. Private repositories protect dashboard configurations, queries, and any embedded credentials or sensitive data from public access.

For Git Sync to work, the authentication credentials you configure in Grafana must have read access to pull dashboard changes from Git to Grafana.

### Write access (push permissions)

Write access controls who can push changes to your repository. It determines who can modify dashboard source code, either directly or through pull requests:

- **Direct write access:** Users with write permission can push commits directly to branches. For Git Sync to push dashboard changes from Grafana to Git, the authentication credentials must have write access to the repository.
- **Protected branches:** Branch protection rules can restrict direct writes and require changes to go through pull requests with review and approval, even for users with write access.

Refer to the [Git Sync setup documentation](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup) for detailed instructions on configuring authentication for your Git provider.

## Control how changes are written in Git Sync

Git Sync supports different modes for writing dashboard changes to your repository, from allowing direct commits to requiring formal review processes.

### Read-only mode

Configure the repository as read-only in Grafana to prevent any writes to Git from the Grafana UI. Dashboards sync from Git to Grafana, but users can't save changes back to Git.

**Use when:** Git is the single source of truth, and all changes must go through direct Git commits or CI/CD processes.

### Direct commit mode

When you select **Enable push to synchronized branch** in the repository settings, Git Sync commits dashboard changes directly to the configured branch without review.

**Use when:** You need rapid iteration and changes don't require formal review, such as in development environments.

### Pull request mode

When you select **Enable pull request option when saving** in the repository settings, or **Enable merge request option when saving** for GitLab, Git Sync saves dashboard changes to a new branch, and you open the pull request in your Git provider. Git Sync doesn't open pull requests. If you select both options, you choose the mode when you save. To require review and approval before merging, enable branch protection at your Git provider.

**Use when:** Changes require review and approval, such as in production environments or when multiple teams collaborate on dashboards.

## Protect your branch

Branch protection rules at your Git provider enforce how users make changes to specific branches. Git Sync doesn't detect these rules to decide how to save changes. If you protect the branch that Git Sync targets, clear **Enable push to synchronized branch** in the repository settings. On GitHub, rules that block direct pushes make the repository health check fail while that option is selected. To read these rules, the credentials need read access to the repository administration settings. Without it, the health check might not detect the rules, and direct pushes fail when Git Sync writes the change.

Common use cases for branch protection include:

- **Production environments:** Changes require approval.
- **Compliance requirements:** You need audit trails and review.
- **Multi-team environments:** Changes need visibility across teams.

Branch protection can enforce various controls, such as requiring pull requests before merging, setting reviewer approval requirements, running automated validation checks, preventing force pushes, and restricting who can push directly to protected branches.

Refer to your Git provider's documentation for specific instructions on configuring branch protection rules.

## Code review assignments

Many Git providers support `CODEOWNERS` files that automatically assign reviewers to pull requests based on which files change. When you open a pull request for changes saved from Grafana, the Git provider can use the `CODEOWNERS` file to assign the appropriate team or users for review.

This way, the teams responsible for dashboards review the changes to them, based on folder path or file patterns.

Refer to your Git provider's documentation for instructions on configuring `CODEOWNERS` files.

## Next steps

For permissions troubleshooting, refer to [Troubleshoot Git Sync permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/troubleshooting/).
