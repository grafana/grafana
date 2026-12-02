import { isIconName, type WithAccessControlMetadata } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import {
  type AppManifest,
  type AppManifestKind,
  type AppManifestSpec,
  getAPIGroup,
  getAppManifests,
} from '@grafana/runtime';
import { getAppPluginMetas } from '@grafana/runtime/internal';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { addManifestKinds, appKindKey, createPage } from './coreKinds';

const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

export function kindsFromManifests(
  manifests: AppManifest[],
  installedPluginIds: ReadonlySet<string>,
  preferredVersions: ReadonlyMap<string, string>
): KindInfo[] {
  return manifests.flatMap(({ spec }) => {
    const pluginId = installedPluginId(spec, installedPluginIds);
    const version = spec.versions.find((v) => v.name === preferredVersions.get(spec.group));
    const kinds = version?.kinds ?? [];
    return pluginId ? kinds.map((kind) => toKindInfo(spec, pluginId, kind)).filter((info) => info !== undefined) : [];
  });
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
  const inFolders = scope === 'Namespaced' && (folderScoped ?? true);
  return {
    group: spec.group,
    kind,
    resource,
    folderScoped: inFolders,
    getLabel: translatedLabel(pluginId, key, 1, label ?? kind),
    getPluralLabel: translatedLabel(pluginId, key, 2, labelPlural ?? plural),
    icon: isIconName(icon) ? icon : 'cube',
    getRoute:
      route?.includes('{name}') && isOwnPage(pluginId, route)
        ? (name: string) => route.replace('{name}', encodeURIComponent(name))
        : undefined,
    getCreateRoute:
      createRoute && isOwnPage(pluginId, createRoute)
        ? createPage(createRoute, canCreate(`${spec.group}/${resource}:create`, inFolders))
        : undefined,
  };
}

function canCreate(action: string, inFolders: boolean) {
  return (folderAccess?: WithAccessControlMetadata) =>
    inFolders && folderAccess
      ? contextSrv.hasPermissionInMetadata(action, folderAccess)
      : contextSrv.hasPermission(action);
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
    const plugins = manifests.filter(({ spec }) => installedPluginId(spec, installed));
    const groups = await Promise.all(plugins.map(({ spec }) => getAPIGroup(spec.group)));
    const preferred = new Map(groups.flatMap((info) => (info ? [[info.group, info.preferredVersion] as const] : [])));
    addManifestKinds(kindsFromManifests(plugins, installed, preferred));
  }
}
