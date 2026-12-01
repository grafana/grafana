import { isIconName } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifest, type AppManifestSpec, getAppManifests } from '@grafana/runtime';
import { getAppPluginMetas } from '@grafana/runtime/internal';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';

import { addKinds } from './coreKinds';

const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

export function kindsFromManifests(manifests: AppManifest[], installedPluginIds: ReadonlySet<string>): KindInfo[] {
  return manifests.flatMap(({ spec }) => {
    const pluginId = installedPluginId(spec, installedPluginIds);
    if (!pluginId) {
      return [];
    }
    const isOwnRoute = (path?: string) =>
      path !== undefined && path.startsWith(`/a/${pluginId}/`) && !path.split('/').includes('..');
    const version = spec.versions.find((v) => v.name === spec.preferredVersion) ?? spec.versions.at(-1);

    return (version?.kinds ?? []).flatMap(({ kind, plural = kind, resource, scope, folderScoped, extensions }) => {
      if (!resource) {
        return [];
      }
      const ui = extensions?.ui ?? {};
      const translate = (count: number, fallback: string) => () =>
        getI18nInstance().t(`${spec.group}/${kind}`, {
          ns: spec.appName,
          count,
          defaultValue: fallback,
          keySeparator: false,
          nsSeparator: false,
        });
      const route = ui.route;
      return [
        {
          group: spec.group,
          kind,
          resource,
          folderScoped: folderScoped ?? scope === 'Namespaced',
          getLabel: kindLabel(translate(1, ui.label ?? kind.toLowerCase())),
          getPluralLabel: kindLabel(translate(2, ui.labelPlural ?? plural)),
          icon: isIconName(ui.icon) ? ui.icon : 'cube',
          getRoute:
            route?.includes('{name}') && isOwnRoute(route)
              ? (name: string) => route.replace('{name}', encodeURIComponent(name))
              : undefined,
          createRoute: isOwnRoute(ui.createRoute) ? ui.createRoute : undefined,
        },
      ];
    });
  });
}

function installedPluginId({ appName, group }: AppManifestSpec, installedPluginIds: ReadonlySet<string>) {
  if (!group.endsWith(PLUGIN_GROUP_SUFFIX)) {
    return undefined;
  }
  return [appName, group.slice(0, -PLUGIN_GROUP_SUFFIX.length)].find((id) => installedPluginIds.has(id));
}

export async function loadManifestKinds(): Promise<void> {
  const manifests = await getAppManifests();
  if (manifests.length > 0) {
    const installed = new Set((await getAppPluginMetas()).map((app) => app.id));
    addKinds(kindsFromManifests(manifests, installed));
  }
}
