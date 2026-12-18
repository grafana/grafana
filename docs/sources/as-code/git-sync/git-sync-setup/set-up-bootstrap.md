---
description: Learn how to set up Grafana's own repositories and connections from a directory on the server, so the instance provisions itself when it starts.
keywords:
  - set up
  - git sync
  - bootstrap
  - as code
  - provisioning
  - file provisioning
  - configuration
labels:
  products:
    - enterprise
    - oss
title: Bootstrap provisioning configuration from a directory
weight: 220
canonical: https://grafana.com/docs/grafana/latest/as-code/git-sync/git-sync-setup/set-up-bootstrap/
---

# Bootstrap provisioning configuration from a directory

Starting in Grafana 13.4.0, you can keep your provisioning configuration in a directory on the Grafana server. Grafana reads that directory when it starts and creates the repositories and connections you put there. The instance is set up before anyone signs in, and you don't have to call the Grafana API.

Use this when Grafana has to start up already configured. For example, when you run Grafana on ephemeral storage, from a container image, or through a pipeline that can't run a setup step afterwards. You keep the configuration in version control with the rest of your deployment.

It works the same way for [Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/) repositories and [file provisioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/) repositories.

{{< admonition type="note" >}}

This feature is available in Grafana open source and Enterprise editions. It isn't available in Grafana Cloud, where you don't control the Grafana configuration file.

The directory only sets up the default organization. If your instance uses more than one organization, you have to configure the other organizations another way, such as the UI, the Grafana CLI, or Terraform.

{{< /admonition >}}

Before you begin, ensure you have the following:

- Access to the Grafana configuration file, `custom.ini` or `grafana.ini`, on the Grafana server.
- A directory on the Grafana server that Grafana can read and write, mounted before Grafana starts.
- The resource files you want the instance to start with. Refer to [Set up Git Sync as code](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-code/) for the `Repository` and `Connection` formats.

## How it works

When you set `bootstrap_path`, Grafana creates a repository called `bootstrap` each time it starts:

- The repository type is `local` and its path is the directory you configured.
- It uses [folderless sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/key-concepts/#sync-targets), because the directory holds your configuration rather than a folder of dashboards.
- You can't change its settings in Grafana. To change them, edit `bootstrap_path` and restart.
- It belongs to the default organization, and so does everything it provisions.

After that, it behaves like any other repository. Grafana syncs every file in the directory, including `Repository` and `Connection` files, so the bootstrap repository sets up the rest of your configuration. Each repository it creates then syncs its own content, which is usually where your dashboards and folders come from.

Grafana checks the repository against the setting on every start. If you change `bootstrap_path`, the change takes effect when you restart, and Grafana doesn't leave the old repository behind.

## Configure the bootstrap directory

Set `bootstrap_path` in the `[provisioning]` section of your Grafana configuration file:

```ini
[provisioning]
bootstrap_path = /etc/grafana/provisioning/bootstrap
```

The path can be absolute, or relative to the Grafana home directory.

Grafana checks the path when it starts and refuses to start if it isn't a path a local repository can read:

- It can't contain `..`, and it can't be `.` on its own.
- It can't contain a hidden component, such as `/etc/.grafana/bootstrap`.
- It can't be `/`, the root of the file system.

Grafana checks the path this closely because setting it allows every local repository to read that directory, before any repository exists.

Grafana also refuses to start if the setting conflicts with the rest of the `[provisioning]` section:

- If you set `repository_types`, it has to include `local`. Grafana doesn't add the type for you, because that would change what the whole instance accepts.
- `allowed_targets` has to include `folderless`, the target the bootstrap repository uses. The default, `folder|folderless`, already includes it.

You don't have to add the bootstrap path to `permitted_provisioning_paths`, because Grafana creates the repository itself. Any _other_ local path still needs an entry, including a path that a repository in your bootstrap directory reads. Refer to [Configure permitted paths](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/file-path-setup/#configure-permitted-paths).

While `bootstrap_path` is set, no repository can use the `instance` sync target. That target is only available when the instance has no other repository, and the bootstrap repository is one.

## Declare your provisioning configuration

Put one resource per file in the directory, in YAML or JSON. The following example declares a GitHub App connection, a repository that uses it, and a dashboard:

```text
/etc/grafana/provisioning/bootstrap
├── connection.yaml
├── repository.yaml
└── welcome-dashboard.json
```

Grafana provisions the dashboards and folders in the directory as well as the resources. Because the bootstrap repository syncs folderless, `welcome-dashboard.json` becomes a top-level dashboard, and a subdirectory becomes a top-level folder.

`connection.yaml` holds the GitHub App credentials. Every repository that references the connection uses them:

```yaml
apiVersion: provisioning.grafana.app/v0alpha1
kind: Connection
metadata:
  name: github-app
spec:
  title: GitHub App
  type: github
  github:
    appID: '<GITHUB_APP_ID>'
    installationID: '<GITHUB_INSTALLATION_ID>'
secure:
  privateKey:
    create: '<BASE64_ENCODED_PRIVATE_KEY>'
```

`repository.yaml` declares the repository that syncs your dashboards:

```yaml
apiVersion: provisioning.grafana.app/v0alpha1
kind: Repository
metadata:
  name: dashboards
spec:
  title: Dashboards
  type: github
  github:
    url: '<GIT_REPO_URL>'
    branch: main
    path: dashboards/
  connection:
    name: github-app
  workflows:
    - write
  sync:
    enabled: true
    intervalSeconds: 60
    target: folder
```

Replace the placeholders with your values:

- _`<GITHUB_APP_ID>`_: The ID of your GitHub App.
- _`<GITHUB_INSTALLATION_ID>`_: The installation ID of your GitHub App.
- _`<BASE64_ENCODED_PRIVATE_KEY>`_: The GitHub App private key, base64 encoded.
- _`<GIT_REPO_URL>`_: The URL of the Git repository to sync.

For all the fields on both resources, refer to [Configuration parameters](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-code/#configuration-parameters).

### Store credentials

Put each credential under `secure`, in a `create` field, as in the examples above. Grafana encrypts the value when it provisions the resource and keeps only a reference to it. The value isn't stored in the Grafana database and it doesn't appear in the API.

The file still holds the plain text value, so treat the bootstrap directory as a secret. Mount it from a Kubernetes Secret or something equivalent, and keep it out of the repository that holds your dashboards.

### Declare a local repository

The directory can also declare `local` repositories, so one setting brings up your [file provisioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/) setup as well:

```yaml
apiVersion: provisioning.grafana.app/v0alpha1
kind: Repository
metadata:
  name: team-dashboards
spec:
  title: Team dashboards
  type: local
  local:
    path: '<LOCAL_PATH>'
  workflows:
    - write
  sync:
    enabled: true
    intervalSeconds: 60
    target: folder
```

Replace _`<LOCAL_PATH>`_ with the directory that holds the dashboards. It has to be outside the bootstrap path, and you have to list it in `permitted_provisioning_paths`. Two repositories can't sync the same files, and the bootstrap repository already syncs everything inside the bootstrap path.

## Change provisioned resources in Grafana

The bootstrap repository can write, so you can still edit the resources it provisions in Grafana. Grafana saves each edit back to the file it came from, which is why you mount the directory read-write. Credential references survive the save, so editing a repository doesn't break its token.

The bootstrap repository's own settings are the exception. They come from `bootstrap_path`, so Grafana shows the repository as read only and you can't open its settings form. Editing them wouldn't last, because the next start applies what the configuration file says.

If you remove a file from the directory, Grafana deletes the resource it declared, like any other repository.

{{< admonition type="caution" >}}

Removing a `Repository` file deletes that repository. If the file doesn't set `metadata.finalizers`, Grafana adds `remove-orphan-resources` to it, so deleting the repository also deletes every dashboard and folder it provisioned. To keep those resources in Grafana as unmanaged instead, set `metadata.finalizers` to `release-orphan-resources`, `remove-pending-jobs`, and `cleanup`.

{{< /admonition >}}

## Stop using the bootstrap directory

Remove the value from `bootstrap_path` and restart Grafana. On the next start, Grafana deletes the bootstrap repository, because nothing in the configuration points at the directory anymore.

{{< admonition type="caution" >}}

Clearing `bootstrap_path` deletes everything the bootstrap repository provisioned. That includes the dashboards and folders in the directory, and the repositories and connections it created, along with the resources those provisioned.

To keep the resources, export them first, or add the `release-orphan-resources` finalizer to each `Repository` file before you clear the setting.

{{< /admonition >}}

Change the setting rather than the repository. Grafana doesn't offer **Delete** on the bootstrap repository, because its settings come from a file. Deleting it through the API cleans up the same resources, but Grafana creates it again on the next start as long as `bootstrap_path` is set.

## Limitations

The bootstrap directory has the following limitations:

- It only provisions the default organization. Grafana rejects a file that names another organization, and there's no way to point a second directory at a second organization.
- It doesn't expand values from environment variables or other files. Each credential has to be in the file, as a `secure` value.
- Grafana creates the repository when it starts. If you delete the repository while Grafana runs, it comes back on the next restart but not before.
- It counts towards `max_repositories`, which defaults to `10`.

## Next steps

- [Set up Git Sync as code](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/git-sync-setup/set-up-code/) for the full `Repository` and `Connection` reference.
- [Set up file provisioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/provision-resources/file-path-setup/) to sync dashboards from a local directory without Git.
- [Work with provisioned repositories](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/use-git-sync/) once the instance is up.
