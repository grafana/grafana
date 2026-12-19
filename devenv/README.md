# Set up your development environment

This folder contains useful scripts and configuration so you can:

- Configure data sources in Grafana for development.
- Configure dashboards for development and test scenarios.
- Set up an SMTP Server + Web Interface for viewing and testing emails.
- Create docker-compose file with databases and fake data.

`./setup.sh` runs from this folder; `make` targets run from the repository root.

## Install Docker

Grafana uses [Docker](https://docker.com) to make the task of setting up databases a little easier. If you do not have it already, make sure you [install Docker](https://docs.docker.com/docker-for-mac/install/) before proceeding to the next step.

## Developer dashboards and data sources

To setup developer dashboards and data sources

```bash
./setup.sh
```

To remove the setup developer dashboards and data sources

```bash
./setup.sh undev
```

After restarting the Grafana server (`make run`), there should be a number of data sources named `gdev-<type>`
provisioned as well as a dashboard folder named `gdev dashboards`. This folder contains dashboard and panel features
tests dashboards.

Please update these dashboards or make new ones as new panels and dashboards features are developed or new bugs are
found. The dashboards are located in the `devenv/dev-dashboards` folder.

## Provisioning bootstrap

`devenv/provisioning-bootstrap` is the dashboard provisioning above done through the system that
also backs Git Sync: `[provisioning] bootstrap_path` points at a local directory and Grafana
registers a local repository over it at startup. No Git involved. It declares a playlist, a
folder tree, two dashboards and a library panel.

```bash
./setup.sh provisioning-bootstrap
```

After `make run` the resources appear under **Administration → Provisioning**, managed by a
repository named `bootstrap`.

This changes the instance in three ways, so read
`devenv/provisioning-bootstrap/README.md` before pointing it at anything you care about: library
panel storage is rerouted instance-wide, the whole of `devenv/datasources.yaml` is linked (it
deletes and overwrites datasources), and the default org must be org 1. Setup asks first, or
takes `BOOTSTRAP_FORCE=1`.

`./setup.sh undev` cleans up in two steps, because the deletion that clearing `bootstrap_path`
triggers still needs the storage settings: the first run clears `bootstrap_path` only, then
restart, then the second unlinks once Grafana confirms the repository is gone. A `conf/custom.ini`
symlink pointing elsewhere is left untouched.

## Git Sync against a local Gitea

The bootstrap above, pointed at a real Git server instead of a directory. The `gitea` docker block
runs Gitea on `localhost:3002` and seeds it with a `grafana/devenv` repository holding a folder
tree and two dashboards; `devenv/provisioning-gitea` declares a `git` repository over it through
`bootstrap_path`, so Git Sync is configured without clicking through the UI.

```bash
make devenv sources=gitea     # repository root
./setup.sh provisioning-gitea # devenv/
```

After `make run`, dashboards edited in Grafana are committed back to Gitea and pushes to Gitea
arrive on the next poll. See `devenv/provisioning-gitea/README.md` and
`devenv/docker/blocks/gitea/README.md`.

Two of the three effects above apply here too — `devenv/datasources.yaml` is linked, and the
default org must be org 1 — but library panel storage is left alone. Only one `bootstrap_path`
can be set at a time, so this and the bootstrap example are mutually exclusive; setup refuses to
switch between them until `./setup.sh undev` has reverted the current one.

## docker-compose with databases

This command creates a docker-compose file with specified databases configured and ready to run. Each database has
a prepared image with some fake data ready to use. For available databases, see `docker/blocks` directory. Notice that
for some databases there are multiple images with different versions. Some blocks such as `slow_proxy_mac` or `apache_proxy_mac` are specifically for Macs.

```bash
make devenv sources=influxdb,prometheus,elastic5
```

Some of the blocks support dynamic change of the image version used in the Docker file. The signature looks like this:

```bash
make devenv sources=postgres,auth/openldap,grafana postgres_version=9.2 grafana_version=6.7.0-beta1
```

### Notes per block

#### Grafana

The grafana block is pre-configured with the dev-datasources and dashboards.

#### Jaeger

Jaeger block runs both Jaeger and Loki container. Loki container sends traces to Jaeger and also logs its own logs into itself so it is possible to setup derived field for traceID from Loki to Jaeger. You need to install a docker plugin for the self logging to work, without it the container won't start. See https://grafana.com/docs/loki/latest/clients/docker-driver/#installing for installation instructions.

#### Graphite

| version | source name | graphite-web port | plaintext port | pickle port |
| ------- | ----------- | ----------------- | -------------- | ----------- |
| 1.1     | graphite    | 8180              | 2103           | 2103        |
| 1.0     | graphite1   | 8280              | 2203           | 2203        |
| 0.9     | graphite09  | 8380              | 2303           | 2303        |

#### MailDev

MailDev block runs an SMTP server and a web UI to test and view emails. This is useful for testing your email notifications locally.

Make sure you configure your .ini file with the following settings:

```ini
[smtp]
enabled = true
skip_verify = true
host = "localhost:1025"
```

You can access the web UI at http://localhost:12080/#/

## Debugging setup in VS Code

An example of launch.json is provided in `.vscode/launch.json`. It basically does what Makefile and .air.toml do. The 'program' field is set to the folder name so VS Code loads all \*.go files in it instead of just main.go.

## Troubleshooting

### Containers that read from log files fail to start (Mac OS)

If you are running Mac OSX, containers that read from the log files (e.g. Telegraf, Fileabeat, Promtail) can fail to start. This is because the default Docker for Mac does not have permission to create `grafana` folder at the `/var/log` location, as it runs as the current user. To solve this issue, manually create the folder `/var/log/grafana`, then start the containers again.

```
sudo mkdir /var/log/grafana
```
