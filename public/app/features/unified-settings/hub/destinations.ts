import { getAppPluginMetasSync } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';
import { isOnPrem } from 'app/core/utils/isOnPrem';

import { isOwnPluginUrl, isSafeIconName, truncateDescription, truncateTitle } from '../safe';
import {
  SETTINGS_GROUPS,
  type SettingsDestination,
  type SettingsGroupId,
  type SettingsPagePlacement,
  type SettingsSchemaSummary,
  type SettingsSectionPlacement,
  settingsHubUrl,
} from '../types';

const GROUP_IDS: ReadonlySet<string> = new Set(SETTINGS_GROUPS.map((group) => group.id));

function isGroupId(value: unknown): value is SettingsGroupId {
  return typeof value === 'string' && GROUP_IDS.has(value);
}

const MAX_PAGES = 50;
const MAX_SECTIONS = 10;
const MAX_REQUIRES = 5;
const MAX_PATHS = 5;
const MAX_SECTION_TITLE_LENGTH = 100;
const SECTION_ID = /^[a-z0-9][a-z0-9_-]*$/;
const RBAC_ACTION = /^[A-Za-z0-9._:-]{1,100}$/;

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

function readSections(value: unknown): SettingsSectionPlacement[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const sections: SettingsSectionPlacement[] = [];
  for (const section of value) {
    if (sections.length >= MAX_SECTIONS) {
      break;
    }
    const props = readRecord(section);
    const id = readString(props.get('id'));
    const title = readString(props.get('title'));
    if (id && title && SECTION_ID.test(id) && !sections.some((known) => known.id === id)) {
      sections.push({ id, title: title.slice(0, MAX_SECTION_TITLE_LENGTH) });
    }
  }
  return sections;
}

/** A destination with the conditions under which it is listed; those are checked when the hub is built */
interface SchemaEntry {
  destination: SettingsDestination;
  /** Any one of these actions is enough */
  requires?: string[];
  env?: SettingsPagePlacement['env'];
  /** Position of the page's section among the declared ones, -1 for none, then its position in the page list */
  rank: [number, number];
}

// An alias that points outside the plugin costs the page that alias, not the page
function readPaths(pluginId: string, value: unknown): string[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }
  const paths = value
    .filter((path): path is string => typeof path === 'string' && isOwnPluginUrl(pluginId, path))
    .slice(0, MAX_PATHS);
  return paths.length > 0 ? paths : undefined;
}

function readPage(
  pluginId: string,
  pluginName: string,
  group: SettingsGroupId,
  sections: SettingsSectionPlacement[],
  position: number,
  value: unknown
): SchemaEntry | undefined {
  const props = readRecord(value);
  const id = readString(props.get('id'));
  const title = readString(props.get('title'));
  const url = readString(props.get('url'));
  if (!id || !title || !url || !isOwnPluginUrl(pluginId, url) || !/^[a-z0-9][a-z0-9_-]*$/i.test(id)) {
    return undefined;
  }
  // A condition that cannot be read leaves the page out: guessing would show it to people it is meant to hide from
  const rawRequires = props.get('requires');
  const requires = Array.isArray(rawRequires) ? rawRequires : rawRequires === undefined ? undefined : [rawRequires];
  const env = props.get('env');
  if (
    (requires !== undefined &&
      (requires.length === 0 ||
        requires.length > MAX_REQUIRES ||
        !requires.every((action): action is string => typeof action === 'string' && RBAC_ACTION.test(action)))) ||
    (env !== undefined && env !== 'cloud' && env !== 'onprem')
  ) {
    return undefined;
  }
  // A section that was not declared costs the page its heading, not its place in the hub
  const sectionId = readString(props.get('section'));
  const sectionIndex = sections.findIndex((section) => section.id === sectionId);
  const section = sections[sectionIndex];
  const icon = props.get('icon');
  return {
    destination: {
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
      paths: readPaths(pluginId, props.get('paths')),
      section: section?.id,
      sectionTitle: section?.title,
    },
    requires,
    env,
    rank: [sectionIndex, position],
  };
}

/**
 * The destinations a plugin's schema declares: its form, unless it opts out with `form: false`, and the pages of
 * its own it lists. A schema with no usable placement still gets its form listed, in the catch-all group: a
 * plugin that declared settings should never silently vanish from the hub.
 */
export function destinationsFromSchema(item: SettingsSchemaSummary): SettingsDestination[] {
  return schemaEntries(item).map((entry) => entry.destination);
}

function schemaEntries(item: SettingsSchemaSummary): SchemaEntry[] {
  const placement = readRecord(item.placement);
  const groupValue = placement.get('group');
  const group = isGroupId(groupValue) ? groupValue : 'apps';
  const icon = placement.get('icon');
  const weight = readNumber(placement.get('weight'));

  // The schema's own title names the plugin where the plugin has several pages ('Assistant'), ahead of the
  // plugin's nav label, which may name a whole section of the product ('AI')
  const pluginName = truncateTitle(readString(placement.get('title')) ?? item.name);
  const sections = readSections(placement.get('sections'));
  const entries: SchemaEntry[] = [];
  if (placement.get('form') !== false) {
    const destination: SettingsDestination = {
      id: `${item.pluginId}/${SCHEMA_PAGE_ID}`,
      pluginId: item.pluginId,
      pluginName,
      pageId: SCHEMA_PAGE_ID,
      title: truncateTitle(readString(placement.get('title')) ?? item.name),
      description: truncateOptional(readString(placement.get('description'))),
      keywords: readKeywords(placement.get('keywords')),
      icon: isSafeIconName(icon) ? icon : undefined,
      group,
      weight,
      source: { kind: 'schema' },
    };
    entries.push({ destination, rank: [-1, 0] });
  }

  const pages = placement.get('pages');
  if (Array.isArray(pages)) {
    const seen = new Set(entries.map((entry) => entry.destination.id));
    let listed = 0;
    for (const page of pages) {
      if (listed >= MAX_PAGES) {
        break;
      }
      const entry = readPage(item.pluginId, pluginName, group, sections, listed, page);
      // The first of two pages with the same id wins, as in a list of ids it is the one the author wrote first
      if (entry && !seen.has(entry.destination.id)) {
        seen.add(entry.destination.id);
        listed++;
        entries.push({ ...entry, destination: { ...entry.destination, weight: entry.destination.weight ?? weight } });
      }
    }
  }
  return entries;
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

function isListedHere({ requires, env }: SchemaEntry): boolean {
  if (requires !== undefined && !requires.some((action) => contextSrv.hasPermission(action))) {
    return false;
  }
  return env === undefined || (env === 'onprem') === isOnPrem();
}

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
  // Where a sectioned plugin's pages go: before its sections, then section by section, each in declared order
  const rank = new Map<string, [number, number]>();
  for (const item of schemas) {
    for (const entry of schemaEntries(item)) {
      if (isListedHere(entry)) {
        byId.set(entry.destination.id, entry.destination);
        rank.set(entry.destination.id, entry.rank);
      }
    }
  }
  const byDeclaredOrder = (a: SettingsDestination, b: SettingsDestination) => {
    const [sectionA, positionA] = rank.get(a.id) ?? [-1, 0];
    const [sectionB, positionB] = rank.get(b.id) ?? [-1, 0];
    if (sectionA === -1 && sectionB === -1) {
      return byWeightThenTitle(a, b);
    }
    return sectionA - sectionB || positionA - positionB;
  };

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
      byDeclaredOrder(a, b)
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
