# One backend, many frontends

Run several frontend branches side by side against one shared backend.
Each worktree gets its own hostname (`grafana-<name>.localhost`), so logins and cookies are separate.
Every host name carries the `grafana-` prefix so it cannot clash with other projects' `.localhost` names.
The name is the worktree directory name (`grafana` is `main`; a `grafana-` prefix is dropped).

## Before you start

- Docker with the Compose v2 plugin is running, and port 80 is free.
- In each worktree you use, run `mise trust` once. mise refuses to read `mise.toml` in a directory it has not been told to trust
  ("Config files … are not trusted"), and every new worktree is a new directory.
- In each worktree you build, run `pnpm install --frozen-lockfile`.

There is no separate setup task: the tasks below start Traefik the first time you run them. Every worktree of the repository (`git worktree list`) is served once it has a build.

## Workflow

1. In the main checkout (`grafana`), run the backend:

   ```bash
   mise run worktree:backend
   ```

   The backend always runs from the main checkout; the task refuses to run anywhere else. It is a plain `make run` with the worktree settings added,
   so it uses that checkout's existing `data/` and `conf/custom.ini` and keeps your dashboards, users and teams. It listens on port 3000.

2. In every worktree whose frontend you want to test, including the main checkout if you want to open its own hostname, build the frontend.
   There is no dev server per worktree: each worktree builds into its own `public/build`, and one shared worktree server serves it. Pick whichever suits you:

   ```bash
   mise run worktree:frontend   # watch and rebuild on every save (no HMR; refresh the browser)
   mise run worktree:build      # build once and exit; rerun after changes
   ```

   You do not have to run a watcher. Several watching rspack processes are heavy, so building once (or letting an agent build when needed) is fine.
   The worktree server serves whatever is in the worktree's `public/` folder, however it got there, so any other build works too as long as it is a worktree of this repository.

3. Open `http://grafana-<name>.localhost` for each worktree. Open <http://grafana-traefik.localhost> for Traefik's own dashboard.

Other tasks:

- `mise run worktree:traefik:down` stops Traefik and the worktree server.
- `mise run worktree:serve` runs the worktree server in the foreground. The build tasks start it in the background, so running it by hand is only needed to watch its output.

Plain `make run` / `pnpm start` are unchanged.

## How it works

The tool is a Go program in `tools/worktree`, run by the mise tasks.

- State lives under `~/.grafana-worktrees` (override with `GRAFANA_WORKTREES_HOME`): one Traefik file, the same for every worktree.
  There is no registry: the worktree server asks `git worktree list` (cached for a few seconds) and names each worktree after its directory.
- A shared Traefik container (`grafana-worktree-traefik`, port 80, defined in `docker-compose.yaml` next to this file) sends the backend's own
  `/public` paths (plugins, API docs) and everything that is not `/public` to the backend, and the rest of `/public` to the worktree server,
  for every `grafana-<name>.localhost` host. It forwards the `Host` header unchanged; that name is the only thing that selects a worktree.
- The worktree server (port 3399, bound to loopback) takes the name from the host, finds the worktree and serves files from `<worktree>/public/` only
  (no path traversal, no symlinks out). It never builds; it serves whatever is on disk and revalidates on every request, so a rebuild shows up on refresh.
  A worktree that has not been built yet gets a 404 that says so, and the backend then falls back to its own assets. `traefik` cannot be a worktree name.
- In development mode the backend does the same with the request's host, but only for a single DNS label with the `grafana-` prefix under `.localhost`, and reads
  `http://grafana-<name>.localhost/public/build/assets-manifest.json` the way it reads any CDN's, so the page loads its bundles from the worktree's own subdomain.
- The backend always uses port 3000 and the worktree server port 3399; worktrees do not get ports of their own.

## Limits

- Requires Docker Desktop (macOS or Windows) with the Compose v2 plugin, port 80, and `*.localhost` resolving to loopback. Browsers resolve `*.localhost` themselves,
  but the backend uses the system resolver to read the manifest; if it does not map to loopback, add `127.0.0.1 grafana-<name>.localhost` to `/etc/hosts`.
  Linux is not supported yet: Traefik reaches the host through `host.docker.internal`, which points at the Docker bridge there.
- There is no hot module replacement: refresh the browser after a rebuild.
- The main checkout needs built `dist/` folders for the `graphite` and `grafana-testdata-datasource` plugins, or the backend fails
  at startup. Copy them from another worktree if the plugin build doesn't work.
- Enterprise is not handled. `make enterprise-dev` overlays enterprise code onto one OSS checkout (the main one by default), so an
  enterprise backend has to run from the main checkout. Worktree frontends are OSS-only, so enterprise-only pages will not appear in them.
  Overlaying enterprise onto a worktree (`GRAFANA_DIR` in `grafana-enterprise`) is untested here.
- You are responsible for the frontends being compatible with the backend.
- Not an authentication boundary; for trusted dev machines only.
