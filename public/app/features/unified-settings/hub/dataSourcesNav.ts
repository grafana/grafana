import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { NavID } from 'app/core/navtree/constants';
import { findNavById, removeNavById, withAppSubUrl } from 'app/core/navtree/utils';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { HUB_NAV_PREFIX } from './navNodes';

export const DATA_SOURCES_NAV_ID = `${HUB_NAV_PREFIX}data-sources`;

const DATA_SOURCES_URL = '/connections/datasources';

/** What the nav needs of a data source; the settings the app was booted with carry all of it */
export interface DataSourceNavSource {
  uid: string;
  name: string;
  type: string;
  isDefault?: boolean;
  meta?: { name?: string; builtIn?: boolean; info?: { logos?: { small?: string } } };
}

export const dataSourceEditUrl = (uid: string) => `${DATA_SOURCES_URL}/edit/${encodeURIComponent(uid)}`;

const collator = new Intl.Collator();

/** The data sources a person can open in the list; the built-in ones (Mixed, Dashboard) have no page of their own */
function listable(dataSources: DataSourceNavSource[]): DataSourceNavSource[] {
  return dataSources
    .filter((source) => source.uid && !source.meta?.builtIn)
    .sort((a, b) => Number(Boolean(b.isDefault)) - Number(Boolean(a.isDefault)) || collator.compare(a.name, b.name));
}

/**
 * Adds a "Data sources" container to the front of Plugins and data: the list, the way to add one, and a page per
 * data source, so that the section nav can drill into them. Core owns it, not a plugin, and the pages stay the
 * Connections routes. Without permission to read data sources there is nothing to list, and the tree is returned
 * as it came. Idempotent: an earlier container is replaced.
 */
export function addDataSourcesNav(tree: NavModelItem[], dataSources: DataSourceNavSource[]): NavModelItem[] {
  const clean = removeNavById(tree, DATA_SOURCES_NAV_ID);
  if (!findNavById(clean, NavID.cfgPlugins) || !contextSrv.hasPermission(AccessControlAction.DataSourcesRead)) {
    return clean;
  }

  const manage: NavModelItem[] = [
    {
      id: `${DATA_SOURCES_NAV_ID}/list`,
      text: t('unified-settings.data-sources.all', 'All data sources'),
      icon: 'list-ul',
      url: withAppSubUrl(DATA_SOURCES_URL),
    },
  ];
  if (contextSrv.hasPermission(AccessControlAction.DataSourcesCreate)) {
    manage.push({
      id: `${DATA_SOURCES_NAV_ID}/new`,
      text: t('unified-settings.data-sources.add', 'Add new data source'),
      icon: 'plus',
      url: withAppSubUrl(`${DATA_SOURCES_URL}/new`),
    });
  }
  const configuration: NavModelItem[] = [];
  for (const source of listable(dataSources)) {
    const logo = source.meta?.info?.logos?.small;
    configuration.push({
      id: `${DATA_SOURCES_NAV_ID}/${source.uid}`,
      text: source.name,
      // The kind of data source, for search; the panel does not show it
      subTitle: source.meta?.name ?? source.type,
      ...(logo ? { img: logo } : { icon: 'database' }),
      url: withAppSubUrl(dataSourceEditUrl(source.uid)),
    });
  }

  // Headings are url-less children, which the section nav renders as sub-headings, as for a plugin's sections
  const heading = (id: string, text: string, children: NavModelItem[]): NavModelItem => ({
    id: `${DATA_SOURCES_NAV_ID}/section/${id}`,
    text,
    hideFromBreadcrumbs: true,
    children,
  });
  const children = [heading('manage', t('unified-settings.data-sources.manage', 'Manage'), manage)];
  if (configuration.length > 0) {
    children.push(
      heading('configuration', t('unified-settings.data-sources.configuration', 'Configuration'), configuration)
    );
  }

  const container: NavModelItem = {
    id: DATA_SOURCES_NAV_ID,
    text: t('unified-settings.data-sources.title', 'Data sources'),
    icon: 'database',
    children,
  };
  const withContainer = (node: NavModelItem): NavModelItem =>
    node.id === NavID.cfgPlugins
      ? { ...node, children: [container, ...(node.children ?? [])] }
      : node.children
        ? { ...node, children: node.children.map(withContainer) }
        : node;
  return clean.map(withContainer);
}
