import { isIconName } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifestKind, type AppManifestSpec, getAPIGroup, getAppManifests } from '@grafana/runtime';
import { getAppPluginMetas } from '@grafana/runtime/internal';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { addManifestKinds, appKindKey, createPage } from './coreKinds';

const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

export function kindsFromManifest(spec: AppManifestSpec, pluginId: string, version: string | undefined): KindInfo[] {
  const kinds = spec.versions.find((v) => v.name === version)?.kinds ?? [];
  return kinds.flatMap((kind) => toKindInfo(spec, pluginId, kind) ?? []);
}

function installedPluginId({ appName, group }: AppManifestSpec, installedPluginIds: ReadonlySet<string>) {
  if (!group.endsWith(PLUGIN_GROUP_SUFFIX)) {
    return undefined;
  }
  return [appName, group.slice(0, -PLUGIN_GROUP_SUFFIX.length)].find((id) => installedPluginIds.has(id));
}

function toKindInfo(spec: AppManifestSpec, pluginId: string, manifestKind: AppManifestKind): KindInfo | undefined {
  const { kind, plural = `${kind}s`, resource, scope, folderScoped, extensions } = manifestKind;
  if (!resource) {
    return undefined;
  }
  const { icon, route, createRoute, label, labelPlural } = extensions?.ui ?? {};
  const key = appKindKey({ group: spec.group, kind });
  return {
    group: spec.group,
    kind,
    resource,
    folderScoped: scope === 'Namespaced' && (folderScoped ?? true),
    getLabel: translatedLabel(pluginId, key, 1, label ?? kind),
    getPluralLabel: translatedLabel(pluginId, key, 2, labelPlural ?? plural),
    icon: isIconName(icon) ? icon : 'cube',
    getRoute:
      route?.includes('{name}') && isOwnPage(pluginId, route)
        ? (name: string) => route.replace('{name}', encodeURIComponent(name))
        : undefined,
    getCreateRoute:
      createRoute && isOwnPage(pluginId, createRoute)
        ? createPage(createRoute, () => contextSrv.hasPermission(`${spec.group}/${resource}:create`))
        : undefined,
  };
}

function translatedLabel(pluginId: string, key: string, count: number, fallback: string) {
  return kindLabel(() =>
    getI18nInstance().t(key, {
      ns: pluginId,
      count,
      defaultValue: fallback,
      keySeparator: false,
      nsSeparator: false,
    })
  );
}

function isOwnPage(pluginId: string, path: string): boolean {
  const pages = `/a/${pluginId}/`;
  return (
    path.startsWith(pages) &&
    new URL(path.replace('{name}', 'name'), 'http://grafana.invalid').pathname.startsWith(pages)
  );
}

export async function loadManifestKinds(): Promise<void> {
  const manifests = await getAppManifests();
  if (manifests.length > 0) {
    const installed = new Set((await getAppPluginMetas()).map((app) => app.id));
    const kinds = await Promise.all(
      manifests.map(async ({ spec }) => {
        const pluginId = installedPluginId(spec, installed);
        return pluginId ? kindsFromManifest(spec, pluginId, (await getAPIGroup(spec.group))?.preferredVersion) : [];
      })
    );
    addManifestKinds(kinds.flat());
  }
}
