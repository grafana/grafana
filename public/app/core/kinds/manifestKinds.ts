import { isIconName } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifestKind, type AppManifestSpec, getAPIGroup, getAppManifests } from '@grafana/runtime';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { addManifestKinds, appKindKey, createPage } from './coreKinds';

const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

export function kindsFromManifest(spec: AppManifestSpec, version: string | undefined): KindInfo[] {
  const kinds = spec.versions.find((v) => v.name === version)?.kinds ?? [];
  return kinds.flatMap((kind) => toKindInfo(spec, kind) ?? []);
}

// HACK: the app manifest does not declare the plugin ID, so its appName stands in as a best-effort match.
function toKindInfo(
  { appName: pluginId, group }: AppManifestSpec,
  manifestKind: AppManifestKind
): KindInfo | undefined {
  const { kind, plural = `${kind}s`, resource, scope, folderScoped, extensions } = manifestKind;
  if (!resource) {
    return undefined;
  }
  const { icon, route, createRoute, label, labelPlural } = extensions?.ui ?? {};
  const key = appKindKey({ group, kind });
  return {
    group,
    kind,
    resource,
    folderScoped: scope === 'Namespaced' && (folderScoped ?? true),
    getLabel: translatedLabel(pluginId, key, label ?? kind),
    getPluralLabel: translatedLabel(pluginId, `${key}-plural`, labelPlural ?? plural),
    icon: isIconName(icon) ? icon : 'cube',
    getRoute:
      route?.includes('{name}') && isOwnPage(pluginId, route)
        ? (name: string) => route.replace('{name}', encodeURIComponent(name))
        : undefined,
    getCreateRoute:
      createRoute && isOwnPage(pluginId, createRoute)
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
  // HACK: only plugin APIs use the .ext.grafana.app suffix, so this check skips:
  // 1. a plugin's settings manifest, whose group is the plugin ID, so that no "Settings" kind is registered
  // 2. the manifests of core apps
  const plugins = (await getAppManifests()).filter(({ spec }) => spec.group.endsWith(PLUGIN_GROUP_SUFFIX));
  const kinds = await Promise.all(
    plugins.map(async ({ spec }) => kindsFromManifest(spec, (await getAPIGroup(spec.group))?.preferredVersion))
  );
  addManifestKinds(kinds.flat());
}
