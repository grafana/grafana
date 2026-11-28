import { getAppPluginMetasSync } from '@grafana/runtime/internal';

import { isOwnPluginUrl, isSafeIconName, truncateDescription, truncateTitle } from '../safe';
import {
  SETTINGS_GROUPS,
  type SettingsDestination,
  type SettingsGroupId,
  type SettingsSchemaSummary,
  settingsHubUrl,
} from '../types';

const GROUP_IDS: ReadonlySet<string> = new Set(SETTINGS_GROUPS.map((group) => group.id));

function isGroupId(value: unknown): value is SettingsGroupId {
  return typeof value === 'string' && GROUP_IDS.has(value);
}

const MAX_PAGES = 50;

/** Page id of the one destination a schema-declared plugin contributes */
export const SCHEMA_PAGE_ID = 'settings';

// Plugin authors write this by hand: keep only what has the right type, so a typo costs the field and not the page
function readString(value: unknown): string | undefined {
  return typeof value === 'string' && value.length > 0 ? value : undefined;
}

const truncateOptional = (text: string | undefined) => (text === undefined ? undefined : truncateDescription(text));

function readNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function readKeywords(value: unknown): string[] | undefined {
  return Array.isArray(value) ? value.filter((word) => typeof word === 'string') : undefined;
}

function readRecord(value: unknown): Map<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? new Map(Object.entries(value))
    : new Map();
}

function readPage(
  pluginId: string,
  pluginName: string,
  group: SettingsGroupId,
  value: unknown
): SettingsDestination | undefined {
  const props = readRecord(value);
  const id = readString(props.get('id'));
  const title = readString(props.get('title'));
  const url = readString(props.get('url'));
  if (!id || !title || !url || !isOwnPluginUrl(pluginId, url) || !/^[a-z0-9][a-z0-9_-]*$/i.test(id)) {
    return undefined;
  }
  const icon = props.get('icon');
  return {
    id: `${pluginId}/${id}`,
    pluginId,
    pluginName,
    pageId: id,
    title: truncateTitle(title),
    description: truncateOptional(readString(props.get('description'))),
    keywords: readKeywords(props.get('keywords')),
    icon: isSafeIconName(icon) ? icon : undefined,
    group,
    weight: readNumber(props.get('weight')),
    source: { kind: 'link', url },
  };
}

/**
 * The destinations a plugin's schema declares: its form, unless it opts out with `form: false`, and the pages of
 * its own it lists. A schema with no usable placement still gets its form listed, in the catch-all group: a
 * plugin that declared settings should never silently vanish from the hub.
 */
export function destinationsFromSchema(item: SettingsSchemaSummary): SettingsDestination[] {
  const placement = readRecord(item.placement);
  const groupValue = placement.get('group');
  const group = isGroupId(groupValue) ? groupValue : 'apps';
  const icon = placement.get('icon');
  const weight = readNumber(placement.get('weight'));

  const destinations: SettingsDestination[] = [];
  if (placement.get('form') !== false) {
    destinations.push({
      id: `${item.pluginId}/${SCHEMA_PAGE_ID}`,
      pluginId: item.pluginId,
      pluginName: item.name,
      pageId: SCHEMA_PAGE_ID,
      title: truncateTitle(readString(placement.get('title')) ?? item.name),
      description: truncateOptional(readString(placement.get('description'))),
      keywords: readKeywords(placement.get('keywords')),
      icon: isSafeIconName(icon) ? icon : undefined,
      group,
      weight,
      source: { kind: 'schema' },
    });
  }

  const pages = placement.get('pages');
  if (Array.isArray(pages)) {
    const seen = new Set(destinations.map((destination) => destination.id));
    let listed = 0;
    for (const page of pages) {
      if (listed >= MAX_PAGES) {
        break;
      }
      const destination = readPage(item.pluginId, item.name, group, page);
      // The first of two pages with the same id wins, as in a list of ids it is the one the author wrote first
      if (destination && !seen.has(destination.id)) {
        seen.add(destination.id);
        listed++;
        destinations.push({ ...destination, weight: destination.weight ?? weight });
      }
    }
  }
  return destinations;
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

const DEFAULT_WEIGHT = 1000;

const byWeightThenTitle = (a: SettingsDestination, b: SettingsDestination) =>
  (a.weight ?? DEFAULT_WEIGHT) - (b.weight ?? DEFAULT_WEIGHT) || collator.compare(a.title, b.title);

export interface DestinationSources {
  /** Core-owned entries for plugins that ship no schema */
  manifest: SettingsDestination[];
  /** From the server's list of plugins that declare settings */
  schemas: SettingsSchemaSummary[];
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
    for (const destination of destinationsFromSchema(item)) {
      byId.set(destination.id, destination);
    }
  }

  // A plugin's pages stay together, ordered by the plugin's lightest page, so one plugin's three pages do not
  // interleave with the next plugin's
  const all = [...byId.values()];
  const pluginWeight = new Map<string, number>();
  for (const destination of all) {
    pluginWeight.set(
      destination.pluginId,
      Math.min(pluginWeight.get(destination.pluginId) ?? Infinity, destination.weight ?? DEFAULT_WEIGHT)
    );
  }
  const order = new Map<string, number>(SETTINGS_GROUPS.map((group, index) => [group.id, index]));
  return all.sort(
    (a, b) =>
      (order.get(a.group) ?? 0) - (order.get(b.group) ?? 0) ||
      (pluginWeight.get(a.pluginId) ?? DEFAULT_WEIGHT) - (pluginWeight.get(b.pluginId) ?? DEFAULT_WEIGHT) ||
      collator.compare(a.pluginId, b.pluginId) ||
      byWeightThenTitle(a, b)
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
