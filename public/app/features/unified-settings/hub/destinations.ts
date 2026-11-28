import { isIconName } from '@grafana/data';
import { getAppPluginMetasSync } from '@grafana/runtime/internal';

import {
  SETTINGS_GROUPS,
  type SettingsDestination,
  type SettingsGroupId,
  type SettingsPlacement,
  type SettingsSchemaItem,
  settingsHubUrl,
} from '../types';

const GROUP_IDS: ReadonlySet<string> = new Set(SETTINGS_GROUPS.map((group) => group.id));

function isGroupId(value: unknown): value is SettingsGroupId {
  return typeof value === 'string' && GROUP_IDS.has(value);
}

/** Page id of the one destination a schema-declared plugin contributes */
export const SCHEMA_PAGE_ID = 'settings';

// Plugin authors write this by hand: keep only what has the right type, so a typo costs the field and not the page
function readPlacement(value: unknown): SettingsPlacement {
  if (typeof value !== 'object' || value === null) {
    return {};
  }
  const props = new Map<string, unknown>(Object.entries(value));
  const [group, title, description, icon, weight, keywords] = [
    'group',
    'title',
    'description',
    'icon',
    'weight',
    'keywords',
  ].map((key) => props.get(key));
  return {
    group: isGroupId(group) ? group : undefined,
    title: typeof title === 'string' ? title : undefined,
    description: typeof description === 'string' ? description : undefined,
    icon: isIconName(icon) ? icon : undefined,
    weight: typeof weight === 'number' ? weight : undefined,
    keywords: Array.isArray(keywords) ? keywords.filter((word) => typeof word === 'string') : undefined,
  };
}

/**
 * The destination a plugin's schema declares. A schema with no usable placement still gets listed, in the
 * catch-all group: a plugin that declared settings should never silently vanish from the hub.
 */
export function destinationFromSchema(item: SettingsSchemaItem): SettingsDestination {
  const spec = item.schema.spec ?? {};
  const placement = readPlacement(spec['x-grafana-settings']);
  const specTitle = typeof spec.title === 'string' ? spec.title : undefined;
  const specDescription = typeof spec.description === 'string' ? spec.description : undefined;

  return {
    id: `${item.pluginId}/${SCHEMA_PAGE_ID}`,
    pluginId: item.pluginId,
    pageId: SCHEMA_PAGE_ID,
    title: placement.title ?? specTitle ?? item.name,
    description: placement.description ?? specDescription,
    keywords: placement.keywords,
    icon: placement.icon,
    group: isGroupId(placement.group) ? placement.group : 'apps',
    weight: placement.weight,
    source: { kind: 'schema' },
  };
}

/** The in-app URL of a destination. The nav, the overview and search all link through here. */
export function destinationUrl(destination: SettingsDestination): string {
  switch (destination.source.kind) {
    case 'link':
      return destination.source.url;
    case 'configPage':
      return settingsHubUrl(destination.pluginId, destination.source.configPageId);
    case 'schema':
      return settingsHubUrl(destination.pluginId);
  }
}

const collator = new Intl.Collator();

const byWeightThenTitle = (a: SettingsDestination, b: SettingsDestination) =>
  (a.weight ?? 1000) - (b.weight ?? 1000) || collator.compare(a.title, b.title);

export interface DestinationSources {
  /** Core-owned entries for plugins that ship no schema */
  manifest: SettingsDestination[];
  /** From the server's schema list */
  schemas: SettingsSchemaItem[];
  /** Whether a plugin is installed and enabled here; manifest entries for others are dropped */
  isInstalled?: (pluginId: string) => boolean;
}

function installedPluginIds(): Set<string> {
  return new Set(getAppPluginMetasSync().map((app) => app.id));
}

/**
 * Every destination the hub lists, ordered by group then weight. A schema destination wins over a manifest
 * entry with the same id; manifest entries for plugins that are not installed are dropped, so the nav
 * reflects the stack and never the deployment list.
 */
export function buildDestinations({
  manifest,
  schemas,
  isInstalled = Set.prototype.has.bind(installedPluginIds()),
}: DestinationSources): SettingsDestination[] {
  const byId = new Map<string, SettingsDestination>();
  for (const entry of manifest) {
    if (isInstalled(entry.pluginId)) {
      byId.set(entry.id, entry);
    }
  }
  for (const item of schemas) {
    const destination = destinationFromSchema(item);
    byId.set(destination.id, destination);
  }

  const order = new Map<string, number>(SETTINGS_GROUPS.map((group, index) => [group.id, index]));
  return [...byId.values()].sort(
    (a, b) => (order.get(a.group) ?? 0) - (order.get(b.group) ?? 0) || byWeightThenTitle(a, b)
  );
}

export function groupDestinations(
  destinations: SettingsDestination[]
): Array<{ id: SettingsGroupId; destinations: SettingsDestination[] }> {
  return SETTINGS_GROUPS.map((group) => ({
    id: group.id,
    destinations: destinations.filter((destination) => destination.group === group.id),
  })).filter((group) => group.destinations.length > 0);
}
