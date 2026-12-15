# Legacy plugin API handler

`Handler` can run inside Grafana or in a standalone gateway. `API` forwards reads
and plugin calls as the authenticated caller. The host authenticates incoming
requests, attaches an `identity.Requester` to their context, and supplies the
caller's concrete namespace to `Serve`.

Settings POST authorization happens inside this package. Configure both:

- `SettingsWriteChecker`: checks `plugins:write` scoped to the target plugin.
  Grafana uses `pluginaccesscontrol.NewSettingsWriteChecker`; a gateway can use
  `pluginaccesscontrol.NewSettingsWriteCheckerWithClient` with its AuthZ client.
  The handler supplies the namespace and an `update` request info record for
  both enabling and disabling.
- `SettingsWriteAPI`: an upstream authenticated as the service, with permission
  to read, create, update, and delete app settings in the target namespace. A
  gateway can supply a reverse proxy using its service access-token transport.
  That transport must replace caller credentials, including cookies and ID
  tokens, before forwarding. Grafana supplies an in-process service identity.

The handler checks the original caller against the canonical plugin ID from
metadata before calling `SettingsWriteAPI`. That upstream is used for the whole
read/modify/write sequence, so a settings writer does not additionally need app
access or plugin installation permissions. Missing write dependencies, denied
checks, and authorization errors fail closed. Settings reads and health,
resource, and proxy calls continue through `API` as the caller.

`MetadataAPI` can independently use service credentials for public metadata.
`MetadataFallback`, when configured, supplies local metadata only if the API
returns 404 before a Plugin record exists. Neither changes settings authorization.

Navigation URLs derive their prefix from the original request path before
`/api/`. `RequestURI` preserves the prefix if an in-process router strips it from
`URL.Path`. Reverse proxies that strip the external prefix can set
`X-Forwarded-Prefix`; it takes precedence over the request path. The proxy should
overwrite this header with its trusted public prefix. No `AppSubURL` configuration
is required on the handler.
