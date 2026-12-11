---
description: Instructions for setting up Git Sync, so you can provision GitHub repositories for use with Grafana.
keywords:
  - set up
  - git integration
  - git sync
  - github
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Set up Git Sync
weight: 300
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/git-sync-setup/
aliases:
  - ../observability-as-code/git-sync/git-sync-setup/
  - ../../observability-as-code/provision-resources/git-sync-setup/
  - ../observability-as-code/provision-resources/git-sync-setup/
  - ../provision-resources/git-sync-setup/
  - ./git-sync-setup/
---

# Set up Git Sync

{{< admonition type="note" >}}

Git Sync functionalities are constantly evolving. [Contact Grafana](https://grafana.com/help/) for support or to report any issues you encounter and help us improve this feature.

{{< /admonition >}}

To set up Git Sync and synchronize your Grafana dashboards and folders with a GitHub repository, follow these steps:

1. Read [Before you begin](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/) carefully.
1. Set up Git Sync [using the UI](#set-up-git-sync-using-the-ui), with [Terraform](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-terraform/), or [as code](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-code/).
1. After setup, [check your dashboards have been synced correctly](#check-your-dashboards-in-grafana).
1. Optionally, you can also [extend Git Sync with webhooks and image rendering](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-extend/).

Alternatively, on-prem file provisioning in Grafana lets you include resources, including folders and dashboard JSON files, that are stored in a local file system. Refer to [Provision resources on-prem](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/) for more details.

## Set up Git Sync using the UI

To set up Git Sync from the Grafana UI, follow these steps:

1. Log in to your Grafana server with an account that has the Grafana Admin flag set.
1. Select **Administration > General > Provisioning** in the left-side menu to access the Git Sync configuration screen. If you already have an active Git Sync connection, go to the **Get started** tab.
1. [Select your provider](#select-your-provider) to start a new Git Sync setup: GitHub, GitLab, Bitbucket, or Pure Git.
1. [Configure the provisioning repository](#configure-the-provisioning-repository).
1. [Choose what content to sync with Grafana](#choose-what-to-synchronize).
1. [Synchronize with external storage](#synchronize-with-external-storage).
1. [Choose additional settings](#choose-additional-settings).

## Select your provider

Git Sync is available for any Git provider through a Pure Git repository type, and has specific enhanced integrations for GitHub, GitHub Enterprise, GitLab and Bitbucket. Refer to [Compatible providers](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/usage-limits#compatible-providers) for more details.

Select any of these options to proceed:

- [GitHub](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup#configure-with-github)
- [GitHub Enterprise (Server and Cloud)](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup#configure-with-github-enterprise)
- [GitLab](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup#configure-with-gitlab)
- [Bitbucket](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup#configure-with-bitbucket)
- [Pure Git](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup#configure-with-pure-git)

### Configure with GitHub

If you want to configure Git Sync for public cloud GitHub, you can connect using a **Personal Access Token**, with **GitHub App**, or with an [**OAuth App**](#connect-with-an-oauth-app). Whichever you choose, make sure you have the following permissions:

- **Administration**: Read-only permission
  - This enables validation of branch protection rules against the configured branch when users can push directly to it
  - In the future, it might be used to check other repository settings and make the setup process smoother
- **Contents**: Read and write permission
- **Metadata**: Read-only permission
- **Pull requests**: Read and write permission
- **Webhooks**: Read and write permission

For information on how to set up each method, refer to:

- [Create a new fine-grained personal access token](https://github.com/settings/personal-access-tokens/new). You need a Personal Access Token from an **Admin** role to set up the repository. GitHub only grants the **Webhooks: Read and write** permission to repository admins, so tokens created by non-admin users can't manage the webhooks Git Sync relies on for instantaneous updates and pull request previews.
- [Create a GitHub App](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/#create-a-github-app).
- [Create an OAuth App](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/#create-an-oauth-app).

#### Connect with a GitHub Personal Access Token

Fill in the following fields:

1. Paste the **Repository URL** for your GitHub repository into the text box.
1. Paste your **Personal Access Token**.

Select **Configure repository** to set up your provisioning folder.

#### Connect with GitHub App

If you want to configure Git Sync for GitHub and authenticate with GitHub App:

- If you already have an existing GitHub App connected, select **Choose an existing app**.
  1. From the drop-down menu, select the connection you want to use.
  1. Paste the **Repository URL** for your GitHub repository into the text box.

- If you want to connect using a new GitHub App, select **Connect to a new app**.
  1. Type in the following fields:
     - The ID of the GitHub App you want to use.
     - The GitHub Installation ID.
     - The Private Key.
  1. Paste the **Repository URL** for your GitHub repository into the text box.

Select **Configure repository** to set up your provisioning folder.

### Configure with GitHub Enterprise

Similarly, you can connect to GitHub Enterprise Server or GitHub Enterprise Cloud using a **Personal Access Token**, with **GitHub App**, or with an [**OAuth App**](#connect-with-an-oauth-app). Refer to [Configure with GitHub](#configure-with-github) for details on the required permissions.

#### Connect with a GitHub Personal Access Token

Fill in the following fields:

1. Paste the **Repository URL** for your GitHub repository into the text box.
1. Paste your **Personal Access Token**.

Select **Configure repository** to set up your provisioning folder.

#### Connect with GitHub App

If you want to configure Git Sync for GitHub Enterprise and authenticate with GitHub App:

- If you already have an existing GitHub App connected, select **Choose an existing app**.
  1. From the drop-down menu, select the connection you want to use.
  1. Paste the **Repository URL** for your GitHub repository into the text box.

- If you want to connect using a new GitHub App, select **Connect to a new app**.
  1. Type in the following fields:
     - The ID of the GitHub App you want to use.
     - The GitHub Installation ID.
     - The Private Key.
     - The URL of your GitHub Enterprise instance.
       - For GitHub Enterprise Cloud, it looks like `https://<enterprise-slug>.ghe.com`.
       - For GitHub Enterprise Server, your custom URL.
  1. Paste the **Repository URL** for your GitHub repository into the text box.

Select **Configure repository** to set up your provisioning folder.

### Configure with GitLab

If you want to configure Git Sync for GitLab, you need a fine-grained GitLab personal access token or an [OAuth App](#connect-with-an-oauth-app). To create a token, [sign in to GitLab](https://gitlab.com/users/sign_in) and open [personal access tokens](https://gitlab.com/-/user_settings/personal_access_tokens). From **Generate token**, select **Fine-grained token**.

Under **Group and project access**, include the project you're connecting. Under **Add resource permissions**, grant these permissions:

- **Code**: Select Download and Push so Git Sync can clone and push the repository.
- **Project**: Select Read so Git Sync can resolve the project's numeric ID.
- **Webhook**: Select Create, Read, Update, and Delete so Git Sync can manage webhooks.
- **Repository**: Select Read so Git Sync can find the merge base for merge request previews.
- **Work Item**: Select Create so Git Sync can comment on merge request previews.

A legacy personal access token, project access token, or group access token uses scopes instead. Create those tokens with the `api`, `read_user`, and `write_repository` scopes.

If you're using a token from a **service account**, you need to add the service account to the GitLab project as a member to avoid authentication issues.

The token must have access to the specific project you're connecting. Git Sync resolves your repository's numeric project ID before it can sync, and this resolution fails if the token isn't scoped to the project.

After creating the token, return to Grafana and fill in the following fields:

1. Paste the token into the **Project Access Token** text box.
1. Paste the **Repository URL** for your GitLab repository into the text box.

{{< admonition type="note" >}}

If the token loses access to the project, or was never scoped to it, Git Sync can't resolve the project ID and the connection fails with a permission denied error. Make sure the token has project-level access, then reconnect the repository.

{{< /admonition >}}

Select **Configure repository** to set up your provisioning folder.

### Configure with Bitbucket

If you want to configure Git Sync for Bitbucket, you need a Bitbucket API token with scopes or an [OAuth App](#connect-with-an-oauth-app). To create a token, [sign in to Bitbucket](https://id.atlassian.com/login?application=bitbucket) and create an API token with these permissions:

- **Repositories**: Read and write permission
- **Pull requests**: Read and write permission
- **Webhooks**: Read, write, and delete permission

Return to Grafana and fill in the following fields:

1. Paste the token into the **API Token** text box.
1. Paste the **Repository URL** for your Bitbucket repository into the text box.

   Use the Git clone URL for the repository, not the URL that appears in your browser's address bar when you view the repository. To find it, select **Clone** in Bitbucket and copy the HTTPS URL. The clone URL ends in `.git`, and its format depends on your Bitbucket deployment:
   - Bitbucket Cloud: `https://bitbucket.org/<workspace>/<repository>.git`
   - Bitbucket Data Center and Server: `https://<bitbucket-host>/scm/<PROJECT>/<repository>.git`

   {{< admonition type="tip" >}}

   If Grafana returns an `ls-refs` error when it connects to the repository, check that you entered the clone URL and not the browser URL.

   {{< /admonition >}}

Select **Configure repository** to set up your provisioning folder.

### Configure with Pure Git

If you're using another Git provider, you need to use the Pure Git option to configure your connection with a Personal Access Token or an [OAuth App](#connect-with-an-oauth-app):

1. Paste the access token or password of the Git repository you want to sync in **Access Token**.
1. Enter a **Username**. Git Sync will use this name to access the Git repository.
1. Paste the **Repository URL** of your Git repository into the text box.

Select **Configure repository** to set up your provisioning folder.

### Connect with an OAuth App

You can connect GitHub, GitHub Enterprise, GitLab, Bitbucket, and Pure Git repositories with an OAuth App. Grafana authorizes the app once and uses the resulting token for every repository that uses the connection.

Before you begin, make sure that the [OAuth connection type is enabled](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/#enable-oauth-connection-types) for your provider, and [create an OAuth App](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-before/#create-an-oauth-app).

To connect with an OAuth App, select **Connect with OAuth App** as the authentication method:

- If you already have an OAuth App connection, select **Choose an existing app**, and select the connection from the **Connection** drop-down menu.
- If you want to connect with a new OAuth App, select **Connect to a new app**:
  1. Enter a **Title** for the connection.
  1. Fill in the fields for your provider:
     - GitHub: **Client ID** and **Client secret**.
     - GitHub Enterprise: **Custom server URL**, **Client ID**, and **Client secret**.
     - GitLab: **Application ID** and **Client secret**.
     - Bitbucket: **Client ID**, **Workspace**, and **Client secret**.
     - Pure Git: **Client ID**, **Client secret**, **Authorization URL**, **Token URL**, and **Scopes**. Also enter the **Repository URL**. If your provider expects a specific username with OAuth tokens, enter it in **Username**, for example `x-token-auth` for Bitbucket.
  1. Click **Create and authorize**. Grafana opens the consent page of your provider in a new tab.
  1. Approve the access.

Next, select **Configure repository** to set up your provisioning folder.

If the connection later shows as **Disconnected**, for example because the token expired or was revoked, go to the **Connections** tab, select the connection, and click **Reauthorize**.

## Configure the provisioning repository

After configuring your connection authentication, continue to enter the details of the repository you want to use for provisioning:

1. Enter a **Branch** to use for provisioning. The default value is `main`.
1. Optionally, you can add a **Path** to a subdirectory where your dashboards are stored.

Select **Choose what to synchronize** to have the connection to your repository verified and continue setup.

## Choose what to synchronize

Next, sync the external resources you specified in the previous step with your Grafana instance. You can store these provisioned resources in Grafana, either at the root of the provisioned folder or in a new folder, without affecting the rest of your instance.

To set up synchronization:

1. Select whether you want to store synced resources in a **new folder or at root level** in Grafana. For more information on these options, refer to [Sync targets](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/key-concepts/#sync-targets). The UI provides information about the available resources you can sync.
1. Enter a **Display name** for your repository connection. All the synced resources from this Git Sync connection will appear under the this name in the Grafana UI.
1. Click **Synchronize with external storage** to continue.
1. You can repeat this process for up to 10 connections.

Optionally, you can export any unmanaged resources into the provisioned folder. See how in [Synchronize with external storage](#synchronize-with-external-storage).

Select **Choose additional settings** to continue setup.

## Synchronize with external storage

To proceed with the sync:

1. Review the known limitations.
1. You may see the experimental checkbox **Migrate existing resources**, which allows you to migrate your unmanaged dashboards to the provisioned folder. If you don't, refer to [Export non-provisioned resources from Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/add-resources/) to learn how to migrate your existing resources.
1. Click **Begin synchronization** to create the Git Sync connection. When the process is completed, you'll see a summary of the synced resources.

Click **Choose additional settings** for the final configuration steps.

## Choose additional settings

In this last step, you can configure additional options for Git Sync. When you're done, click **Finish** to complete the setup.

### Sync interval

Use the **Sync interval (seconds)** setting to indicate how often you want your Grafana instance to automatically pull updates from the folder managed with Git Sync. The default value is 300 seconds in Grafana Cloud, and 60 seconds in Grafana OSS/Enterprise.

### Optional settings

You can also select these optional settings:

- Check **Read only** to ensure resources can't be modified in Grafana.
- Check **Enable pull request option when saving** to choose whether to open a pull request when saving changes. If the repository does not allow direct changes to the main branch, a pull request may still be required.
- Check **Enable push to configured branch** to allow direct commits to the configured branch.
- Check **Generate dashboards previews** to create preview links for pull requests. This option requires using image rendering and activating public access.

After deciding on these options, you can chose to configure **Webhooks** or a verified account with the **Commit options**. Alternatively, if you want your your commits to remain unsigned, click **Save** to continue.

### Webhook options

In the **Webhook options** menu, you can type in an URL to override the auto-detected URL used to register webhooks. Make sure you have the appropriate permissions to set up and manage webhooks.

You can also check the **Disable webhook integration**. When checked, Grafana doesn't register or receive webhook events, and polls the repository on an interval instead. Use this when your Grafana instance is not reachable from the public internet.

Git providers limit the amount of webhooks they allow in their repositories. Refer to [Webhook limits](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-extend#webhook-limits) for more information and to learn how to proceed if you reach these limits.

### Signed commit options

Starting in Grafana 13.1.0, you can **configure a verified account** with a signing key, allowing you to enforce your users to sign commits so your Git provider can mark them as _Verified_. Git Sync supports GPG, SSH, and S/MIME keys.

Starting in Grafana 13.2.0, by default all commits use the signed-in Grafana user as the commit author. For more details, refer to [Authoring options](#authoring-options).

For the moment, Git Sync doesn't support:

- Passphrase-protected keys.
- Verification of individual accounts.

Follow the UI wizard to fill in the required fields to set up any of these options, and refer to the sections below for more details.

#### Pre-requirements

In order to implement signed commits, make sure that you set up a specific verification account in your Git provider. You'll need your account's signing key, name and email to set up verification.

For more details on how to create your keys for Git authentication, refer to the official documentation:

- GitHub: [Managing commit signature verification](https://docs.github.com/en/authentication/managing-commit-signature-verification)
- GitLab: [Signed commits](https://docs.gitlab.com/user/project/repository/signed_commits/)
- Bitbucket: [Controlling access to code](https://confluence.atlassian.com/bitbucketserver/controlling-access-to-code-776639770.html)

#### Example: Sign your commits with an SSH key

To enforce signed commits using an SSH key follow these steps:

1. Open the **Commit options (advanced)** menu.
1. Under **Commit signing**, select **SSH**.
1. Fill in the following fields:
   - The **private key** for the account to verify.
   - The signer's **name** to be displayed in your Git provider.
   - The signer's **e-mail address**, which must match the one in the signing key.
1. Click **Save**.

After completing the key configuration, any commits your users make to the provisioned folder will appear as **Verified**.

### Authoring options

Starting in Grafana 13.2.0, you can **include authoring information** to your commits.

#### Authoring in unsigned commits

If you don't enable commit signing:

- If you add an author override, the `author` for every commit will be the configured override.
- If you don't select author override, the signed-in Grafana user name and email will be used as the commit author.

#### Authoring in signed commits

If you enable commit signing:

- If you enable the signer as the commit author, Git Sync will use the signer name and email as the author to all commits.
- If you don't enable the signer as the commit author, the signed-in Grafana user name and email will be used as the commit `author`, and the `committer` will be the configured signer.

## Check your dashboards in Grafana

Make sure that your synced dashboards are available at the location that you specified:

1. Go to **Dashboards**.
1. Look for the name of the dashboard in the **Name** column.

Now that your resources are synced, you can customize the name, change the branch, and create a pull request (PR) for it. Refer to [Manage provisioned repositories with Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/use-git-sync/) for more information.

## Update or delete your synced resources

To update or delete your repository configuration after you've completed setup:

1. Log in to your Grafana server with an account that has the Grafana Admin flag set.
1. Select **Administration > General > Provisioning**.
1. Go to the **Repositories** tab, and locate the repository you want to modify.
1. Select **Settings** to access the **Configure repository** screen:

- To modify your configuration, update any of the settings and select **Save**.
- To delete the repository, click **Delete**. You can either keep the synced resources or delete them.

## Next steps

You've successfully set up Git Sync to manage your Grafana dashboards through version control. Your dashboards are now synchronized with a GitHub repository, enabling collaborative development and change tracking.

To learn more about using Git Sync refer to the following documents:

- [Set up instantaneous pulling and dashboard previews in Pull Requests](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-extend)
- [Work with provisioned repositories with Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/use-git-sync/)
- [Work with provisioned dashboards](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/provisioned-dashboards/)
- [Add existing resources to your synced folder](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/add-resources/)
- [Git Sync deployment scenarios](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/scenarios)
