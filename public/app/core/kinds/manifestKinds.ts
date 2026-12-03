import { isIconName } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifestKind, type AppManifestSpec, getAPIGroup, getAppManifests } from '@grafana/runtime';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { addManifestKinds, appKindKey, createPage } from './coreKinds';

// HACK: a manifest does not say whether it is a plugin's API, so its group name decides. The router serves plugin APIs
// only under this suffix, so the check skips core apps and a plugin's settings manifest, whose group is the plugin ID.
// This is fragile: it depends on a naming rule, not on a field the manifest declares.
const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

export function kindsFromManifest(spec: AppManifestSpec, version: string | undefined): KindInfo[] {
  const kinds = spec.versions.find((v) => v.name === version)?.kinds ?? [];
  return kinds.flatMap((kind) => toKindInfo(spec, kind) ?? []);
}

function toKindInfo({ appName, group }: AppManifestSpec, manifestKind: AppManifestKind): KindInfo | undefined {
  const { kind, plural = `${kind}s`, resource, scope, folderScoped, extensions } = manifestKind;
  if (!resource) {
    return undefined;
  }
  const { icon, route, createRoute, label, labelPlural } = extensions?.ui ?? {};
  const key = appKindKey({ group, kind });
  // HACK: a manifest names no plugin, so `appName` stands in for the plugin ID in page paths and the translation
  // namespace. A plugin whose `appName` differs from its ID gets no page links and no translated labels.
  return {
    group,
    kind,
    resource,
    folderScoped: scope === 'Namespaced' && (folderScoped ?? true),
    getLabel: translatedLabel(appName, key, label ?? kind),
    getPluralLabel: translatedLabel(appName, `${key}-plural`, labelPlural ?? plural),
    icon: isIconName(icon) ? icon : 'cube',
    getRoute:
      route?.includes('{name}') && isOwnPage(appName, route)
        ? (name: string) => route.replace('{name}', encodeURIComponent(name))
        : undefined,
    getCreateRoute:
      createRoute && isOwnPage(appName, createRoute)
        ? createPage(createRoute, () => contextSrv.hasPermission(`${group}/${resource}:create`))
        : undefined,
  };
}

function translatedLabel(pluginId: string, key: string, fallback: string) {
  return kindLabel(() =>
    getI18nInstance().t(key, {
      ns: pluginId,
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
  const plugins = (await getAppManifests()).filter(({ spec }) => spec.group.endsWith(PLUGIN_GROUP_SUFFIX));
  const kinds = await Promise.all(
    plugins.map(async ({ spec }) => kindsFromManifest(spec, (await getAPIGroup(spec.group))?.preferredVersion))
  );
  addManifestKinds(kinds.flat());
}
