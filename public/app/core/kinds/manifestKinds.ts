import { isIconName } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import {
  type AppManifestKind,
  AppManifestKindScope,
  type AppManifestSpec,
  getAPIGroup,
  getAppManifests,
} from '@grafana/runtime';
import { getAppPluginMetas } from '@grafana/runtime/internal';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';
import { contextSrv } from 'app/core/services/context_srv';

import { addManifestKinds, appKindKey, createPage } from './coreKinds';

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
  return {
    group,
    kind,
    resource,
    folderScoped: scope === AppManifestKindScope.Namespaced && (folderScoped ?? true),
    getLabel: translatedLabel(appName, key, 1, label ?? kind),
    getPluralLabel: translatedLabel(appName, key, 2, labelPlural ?? plural),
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
    // HACK: the manifests API lists the apps of every stack, and a manifest names no plugin. Matching `appName` to an
    // installed plugin ID stands in until the router filters the manifests by namespace.
    const installed = new Set((await getAppPluginMetas()).map((app) => app.id));
    const kinds = await Promise.all(
      manifests.map(async ({ spec }) =>
        installed.has(spec.appName) ? kindsFromManifest(spec, (await getAPIGroup(spec.group))?.preferredVersion) : []
      )
    );
    addManifestKinds(kinds.flat());
  }
}
