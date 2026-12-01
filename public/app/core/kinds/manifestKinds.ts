import { isIconName } from '@grafana/data';
import { getI18nInstance } from '@grafana/i18n/internal';
import { type AppManifest, getAppManifests } from '@grafana/runtime';
import { type KindInfo, kindLabel } from '@grafana/runtime/unstable';

import { addKinds } from './coreKinds';

const PLUGIN_GROUP_SUFFIX = '.ext.grafana.app';

export function kindsFromManifests(manifests: AppManifest[]): KindInfo[] {
  return manifests
    .filter(({ spec }) => spec.group.endsWith(PLUGIN_GROUP_SUFFIX))
    .flatMap(({ spec }) => {
      const pluginIds = [spec.appName, spec.group.slice(0, -PLUGIN_GROUP_SUFFIX.length)];
      const isOwnRoute = (path?: string) =>
        path !== undefined && pluginIds.some((id) => path.startsWith(`/a/${id}/`)) && !path.split('/').includes('..');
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

export async function loadManifestKinds(): Promise<void> {
  addKinds(kindsFromManifests(await getAppManifests()));
}
