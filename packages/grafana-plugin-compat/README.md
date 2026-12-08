# @grafana/plugin-compat

> **@grafana/plugin-compat is currently in ALPHA**.

Compatibility shims that let Grafana plugins adopt new Grafana host APIs right away, with an automatic fallback for hosts that don't have them yet. Published and versioned independently of Grafana's release cycle so plugin authors can pin it without coupling to a Grafana version.

Each function checks for the new host API at runtime and falls back to the legacy equivalent when it's not available, so a single call works across Grafana versions.

Ships both ESM and CommonJS builds, so it works with `import` and `require`.

## Install

```sh
npm install @grafana/plugin-compat
```

### Peer dependencies

The package declares these peer dependencies: `@grafana/data`, `@grafana/runtime` and `@grafana/schema` at `>=12.0.0`, and `react` at `>=18`.

## Domains

- `@grafana/plugin-compat/datasources` — `getDataSourceInstance`,
  `getDataSourceInstanceList`, `getDataSourceInstanceListItem`,
  `getDataSourceInstanceSettings`,
  `getDefaultDataSourceInstanceListItem` and its
  `useDefaultDataSourceInstanceListItem` hook, `useDataSourceInstanceList`,
  `useDataSourceInstanceListItem`, `registerRuntimeDataSourceInstance`, and
  `callDataSourcePluginProxy`. Replacements for `getDataSourceSrv()` methods and
  the `getBackendSrv()` datasource-proxy endpoint.
- `@grafana/plugin-compat/apps` — `getPluginSettings`, `updateAppPluginSettings`,
  `getAppPluginHealth`, and `callAppPluginProxy`. Replacements for the
  `getBackendSrv()` plugin-settings, app-health, and plugin-proxy endpoints.

## Usage

```ts
import {
  callDataSourcePluginProxy,
  getDataSourceInstance,
  getDataSourceInstanceList,
  getDataSourceInstanceListItem,
  getDefaultDataSourceInstanceListItem,
  registerRuntimeDataSourceInstance,
  useDataSourceInstanceListItem,
  useDefaultDataSourceInstanceListItem,
} from '@grafana/plugin-compat/datasources';
import { callAppPluginProxy, getAppPluginHealth, getPluginSettings } from '@grafana/plugin-compat/apps';

const ds = await getDataSourceInstance({ uid: 'my-uid' });
const settings = await getPluginSettings('my-plugin-id');
const health = await getAppPluginHealth('my-plugin-id');
const proxyResponse = await callAppPluginProxy({
  pluginId: 'myorg-myplugin-app',
  routePath: 'my-route/resource',
});
const dataSourceProxyResponse = await callDataSourcePluginProxy<Blob>({
  pluginId: 'myorg-myplugin-datasource',
  uid: 'my-uid',
  routePath: 'render',
  request: {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    data: { query: 'cpu' },
    params: { format: 'pprof' },
    responseType: 'blob',
  },
});
const profile = dataSourceProxyResponse?.data;

// `undefined` unless the org default is one of the items.
const items = await getDataSourceInstanceList({ type: 'prometheus' });
const defaultProm = await getDefaultDataSourceInstanceListItem(items);

const { isLoading, error, item } = useDefaultDataSourceInstanceListItem(items);

// Identity and plugin metadata only, without `jsonData`, `url` or `access`.
const lokiListItem = await getDataSourceInstanceListItem({ uid: 'my-loki-uid' });
const { item: lokiItem } = useDataSourceInstanceListItem({ uid: 'my-loki-uid' });

// Throws if a data source with the same uid is already registered.
registerRuntimeDataSourceInstance({ dataSource: new MyRuntimeDataSource('my-plugin-id', 'my-uid') });
```

`getAppPluginHealth` resolves with the health result for both healthy and unhealthy responses. Inspect `health?.status`; authentication, transport, and other non-health failures reject. The k8s path defaults an omitted message to an empty string; legacy health responses are returned unchanged. Known non-app plugins return `undefined` when k8s metadata is available.

`callAppPluginProxy` sends a GET request to a configured app proxy route; `routePath` is relative, without a leading slash. It uses the host's stable `@grafana/runtime` export when available, otherwise the legacy `/api/plugin-proxy/:pluginId/*` endpoint. The optional `apiVersion` is ignored by legacy requests; `showErrorAlert` defaults to `false`.

`callDataSourcePluginProxy` sends a request to a configured datasource proxy route. Pass the plugin's `pluginId`, the datasource instance's `uid`, and a relative `routePath` without a leading slash. It uses the host's stable `@grafana/runtime` export when available, otherwise the legacy `/api/datasources/proxy/uid/:uid/*` endpoint. The optional `apiVersion` is forwarded to the stable export and ignored by the fallback; `showErrorAlert` defaults to `false`.

Without `request`, it sends GET. Supply `request` to set `method` (defaults to GET), `headers`, `data`, `params`, `abortSignal`, `credentials`, or `responseType` (`json`, `text`, `blob`, or `arraybuffer`). When using `request.params`, pass raw query values and leave the query string and fragment out of `routePath`.

For example, to send `GET search?q=api%20gateway&limit=10` through a configured proxy route:

```ts
const response = await callDataSourcePluginProxy({
  pluginId: 'myorg-myplugin-datasource',
  uid: 'my-uid',
  routePath: 'search',
  request: { params: { q: 'api gateway', limit: 10 } },
});
```

All successful requests return `FetchResponse<T>`, including `data`, `status`, and `headers`. Starting in `0.13.0`, callers must read the payload from `response.data`, including calls without request options. HTTP failures reject with `FetchError`. Metadata identifying a non-datasource plugin can still result in `undefined`.

On hosts with the async APIs, a data source registered this way is not visible
to `getDataSourceSrv()`. Look it up with `getDataSourceInstance` instead.
