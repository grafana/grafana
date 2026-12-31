---
description: Troubleshoot common Git Sync permission issues, such as permission denied errors, Git provider authentication failures, and branch protection problems.
keywords:
  - git sync
  - permissions
  - access control
  - troubleshooting
  - branch protection
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Troubleshoot Git Sync permissions
menuTitle: Troubleshoot permissions
weight: 500
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/access-control/troubleshooting/
---

# Troubleshoot Git Sync permissions

Use the following sections to diagnose and fix common permission issues in Git Sync, both at the Grafana level and at your Git provider level.

## "Permission denied" when saving a dashboard

**Cause:** The user doesn't have the **Edit** or **Admin** permission on the provisioned folder.

**Solution:**

1. Navigate to the provisioned folder in Grafana.
1. Select **Folder actions > Manage permissions** and verify the user's folder-level permissions.
1. Grant the user or their team the **Edit** or **Admin** permission on the folder.

Refer to [Git Sync folder permissions](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/folder-permissions/) for more information.

## Git Sync fails with "403 Forbidden" or "Unauthorized"

**Cause:** The Git provider authentication credentials don't have the required repository permissions.

**Solution:**

1. Verify that the authentication credentials, such as a GitHub App or a personal access token, have **read and write** permissions on the repository.
1. If you use a GitHub App or OAuth app, verify that it's installed and authorized for the target repository.
1. If you use the pull request option, check that the credentials can push to new branches.
1. Verify that the authentication credentials haven't expired.
1. If the tokens are expired or revoked, generate new credentials and update the Git Sync connection configuration.

Refer to [Required permissions at the Git provider level](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/#required-permissions-at-the-git-provider-level) for more information.

## Dashboard changes commit directly instead of creating pull requests

**Cause:** The repository allows direct writes to the configured branch. Git Sync doesn't detect branch protection to decide how to save changes, and it never opens pull requests. The repository's workflow settings in Grafana control whether Git Sync commits changes directly or saves them to a new branch, from which you open the pull request in your Git provider.

**Solution:**

1. In the repository settings in Grafana, clear **Enable push to synchronized branch** and select **Enable pull request option when saving**, or **Enable merge request option when saving** for GitLab.
1. To require review before merging, enable branch protection on the configured branch at your Git provider.

Refer to [Control how changes are written in Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/#control-how-changes-are-written-in-git-sync) for more information.

## Repository health check fails after enabling branch protection

**Cause:** On GitHub, if the configured branch requires a pull request before merging, is locked, or has a ruleset that requires a pull request, the health check fails while **Enable push to synchronized branch** is selected. The check returns an error that starts with `branch "<branch>" has protection rules that prevent direct pushes`, lists the rules it found, and ends with `the "write" workflow is not compatible with this branch`. The repository becomes unhealthy, and Git Sync doesn't fall back to pull requests. Other Git providers don't run this check, so direct writes to a protected branch fail when Git Sync pushes the change.

**Solution:** In the repository settings in Grafana, clear **Enable push to synchronized branch** and keep **Enable pull request option when saving** selected.

Refer to [Protect your branch](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/access-control/permissions-git/#protect-your-branch) for more information.

## Repository health check can't read branch protection rules

**Cause:** When **Enable push to synchronized branch** is selected on GitHub, the health check reads the branch protection rules and repository rulesets for the configured branch. If GitHub returns an error for either request, for example because the credentials are invalid, can't see these settings, or GitHub is unavailable, the check fails with `failed to check branch protection for branch "<branch>"` or `failed to check repository rulesets for branch "<branch>"`, followed by the error from GitHub. If GitHub denies access with `403 Forbidden`, Git Sync skips the check instead, so the repository stays healthy and direct pushes fail later.

**Solution:** Check that the credentials are valid and that they have **Administration: Read** on the repository, for a GitHub App or a fine-grained personal access token. If GitHub was unavailable, wait and run the health check again.
