import { type AppPluginConfig } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';
import { isOnPrem } from 'app/core/utils/isOnPrem';

import { isOwnPluginUrl, isSafeIconName, isSafeResourceRef, truncateDescription, truncateTitle } from '../safe';
import {
  CORE_SETTINGS_OWNER,
  ORG_PREFERENCES_DESTINATION_ID,
  SETTINGS_GROUPS,
  type SettingsDestination,
  type SettingsDestinationSource,
  type SettingsGroupId,
  settingsHubUrl,
} from '../types';

const GROUP_IDS: ReadonlySet<string> = new Set(SETTINGS_GROUPS.map((group) => group.id));

function isGroupId(value: unknown): value is SettingsGroupId {
  return typeof value === 'string' && GROUP_IDS.has(value);
}

const MAX_PAGES = 100;
const MAX_SECTIONS = 10;
const MAX_ACTIONS = 5;
const MAX_PATHS = 5;
const MAX_SECTION_TITLE_LENGTH = 100;
const PAGE_ID = /^[a-z0-9][a-z0-9_-]*$/;
const RBAC_ACTION = /^[A-Za-z0-9._:-]{1,100}$/;
const ROLE_RANK: ReadonlyMap<unknown, number> = new Map([
  ['Viewer', 1],
  ['Editor', 2],
  ['Admin', 3],
]);

/** Page id of the form destination a plugin with `form: true` contributes */
export const SCHEMA_PAGE_ID = 'settings';

interface Section {
  id: string;
  title: string;
}

// Plugin authors write plugin.json by hand: keep only what has the right type, so a typo costs the field and not
// the page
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

function readSections(value: unknown): Section[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const sections: Section[] = [];
  for (const section of value) {
    if (sections.length >= MAX_SECTIONS) {
      break;
    }
    const props = readRecord(section);
    const id = readString(props.get('id'));
    const title = readString(props.get('title'));
    if (id && title && PAGE_ID.test(id) && !sections.some((known) => known.id === id)) {
      sections.push({ id, title: title.slice(0, MAX_SECTION_TITLE_LENGTH) });
    }
  }
  return sections;
}

/** A destination with the conditions under which it is listed; those are checked when the hub is built */
interface AppEntry {
  destination: SettingsDestination;
  /** Any one of these actions is enough */
  actions?: string[];
  /** Least org role the user needs */
  role?: number;
  env?: 'cloud' | 'onprem';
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

// Exactly one of `path` and `resource`: a page that names both, or neither usable, says nothing reliable.
// The plugin's own settings object (`{group: <pluginId>, resource: 'app'}`) is the schema form's: such a page is
// that form, placed where the page says, and is dropped when the plugin has no form.
function readSource(
  pluginId: string,
  props: Map<string, unknown>,
  hasForm: boolean
): SettingsDestinationSource | undefined {
  const path = props.get('path');
  const resource = props.get('resource');
  if (path !== undefined && resource === undefined) {
    return typeof path === 'string' && isOwnPluginUrl(pluginId, path) ? { kind: 'link', url: path } : undefined;
  }
  if (
    resource !== undefined &&
    path === undefined &&
    isSafeResourceRef(resource) &&
    isOwnApiGroup(pluginId, resource.group)
  ) {
    const { group, version, resource: plural, name } = resource;
    if (group === pluginId && plural === 'app') {
      return hasForm ? { kind: 'schema' } : undefined;
    }
    // Settings objects live in the caller's namespace; plugin.json has no way to say otherwise
    return { kind: 'resource', group, version, resource: plural, name, namespaced: true };
  }
  return undefined;
}

/**
 * Whether a plugin may point a page at objects of this API group: its own settings API (the plugin id) or an
 * extension group. A plugin naming a core group would put Grafana's own objects under its title; only the core
 * manifest lists those.
 */
function isOwnApiGroup(pluginId: string, group: string): boolean {
  return group === pluginId || group.endsWith('.ext.grafana.app');
}

function readPage(
  pluginId: string,
  pluginName: string,
  group: SettingsGroupId,
  sections: Section[],
  position: number,
  value: unknown,
  hasForm: boolean
): AppEntry | undefined {
  const props = readRecord(value);
  const id = readString(props.get('id'));
  const title = readString(props.get('title'));
  const source = readSource(pluginId, props, hasForm);
  if (!id || !title || !source || !PAGE_ID.test(id)) {
    return undefined;
  }
  // A condition that cannot be read leaves the page out: guessing would show it to people it is meant to hide from
  const rawActions = props.get('actions');
  const actions = Array.isArray(rawActions)
    ? rawActions.filter((action): action is string => typeof action === 'string' && RBAC_ACTION.test(action))
    : undefined;
  const role = props.get('role');
  const env = props.get('env');
  if (
    (rawActions !== undefined &&
      (!Array.isArray(rawActions) ||
        actions === undefined ||
        actions.length === 0 ||
        actions.length > MAX_ACTIONS ||
        actions.length !== rawActions.length)) ||
    (role !== undefined && !ROLE_RANK.has(role)) ||
    (env !== undefined && env !== 'cloud' && env !== 'onprem')
  ) {
    return undefined;
  }
  // A section that was not declared costs the page its heading, not its place in the hub
  const sectionId = readString(props.get('section'));
  const sectionIndex = sections.findIndex((section) => section.id === sectionId);
  const section = sections[sectionIndex];
  const icon = props.get('icon');
  const pageId = source.kind === 'schema' ? SCHEMA_PAGE_ID : id;
  return {
    destination: {
      id: `${pluginId}/${pageId}`,
      pluginId,
      pluginName,
      pageId,
      title: truncateTitle(title),
      description: truncateOptional(readString(props.get('description'))),
      keywords: readKeywords(props.get('keywords')),
      icon: isSafeIconName(icon) ? icon : undefined,
      group,
      weight: readNumber(props.get('weight')),
      source,
      paths: readPaths(pluginId, props.get('paths')),
      section: section?.id,
      sectionTitle: section?.title,
    },
    actions,
    role: ROLE_RANK.get(role),
    env,
    rank: [sectionIndex, position],
  };
}

/**
 * The destinations an app's plugin.json `settings` declares: its form with `form: true`, and the pages it lists.
 * A missing or unknown group costs the plugin its topic, not its place: it is listed with the other apps.
 */
export function destinationsFromApp(app: AppPluginConfig): SettingsDestination[] {
  return appEntries(app).map((entry) => entry.destination);
}

function appEntries(app: AppPluginConfig): AppEntry[] {
  if (typeof app.settings !== 'object' || app.settings === null || Array.isArray(app.settings)) {
    return [];
  }
  const settings = readRecord(app.settings);
  const groupValue = settings.get('group');
  const group = isGroupId(groupValue) ? groupValue : 'apps';
  const icon = settings.get('icon');
  const weight = readNumber(settings.get('weight'));

  // The settings title names the plugin where it has several pages ('Assistant'), ahead of the plugin's nav
  // label, which may name a whole section of the product ('AI')
  const pluginName = truncateTitle(readString(settings.get('title')) ?? readString(app.name) ?? app.id);
  const sections = readSections(settings.get('sections'));
  const entries: AppEntry[] = [];
  const hasForm = settings.get('form') === true;
  if (hasForm) {
    const destination: SettingsDestination = {
      id: `${app.id}/${SCHEMA_PAGE_ID}`,
      pluginId: app.id,
      pluginName,
      pageId: SCHEMA_PAGE_ID,
      title: pluginName,
      description: truncateOptional(readString(settings.get('description'))),
      keywords: readKeywords(settings.get('keywords')),
      icon: isSafeIconName(icon) ? icon : undefined,
      group,
      weight,
      source: { kind: 'schema' },
    };
    entries.push({ destination, rank: [-1, 0] });
  }

  const pages = settings.get('pages');
  if (Array.isArray(pages)) {
    const seen = new Set(entries.map((entry) => entry.destination.id));
    let formPlaced = false;
    let listed = 0;
    for (const page of pages) {
      if (listed >= MAX_PAGES) {
        break;
      }
      const entry = readPage(app.id, pluginName, group, sections, listed, page, hasForm);
      if (
        entry?.destination.source.kind === 'schema' &&
        !formPlaced &&
        entries[0]?.destination.source.kind === 'schema'
      ) {
        formPlaced = true;
        // The page places the form; the form's own entry gives way, keeping its icon and keywords as defaults
        const form = entries[0].destination;
        entries[0] = {
          ...entry,
          destination: {
            ...entry.destination,
            icon: entry.destination.icon ?? form.icon,
            keywords: entry.destination.keywords ?? form.keywords,
            weight: entry.destination.weight ?? weight,
          },
        };
        listed++;
        continue;
      }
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
    case 'resource':
      return settingsHubUrl(destination.pluginId, destination.pageId);
    case 'schema':
      return settingsHubUrl(destination.pluginId);
  }
}

const collator = new Intl.Collator();

const DEFAULT_WEIGHT = 1000;

function isListedHere({ actions, role, env }: AppEntry): boolean {
  if (actions !== undefined && !actions.some((action) => contextSrv.hasPermission(action))) {
    return false;
  }
  // Like includes[].role: a higher org role, or a server admin, sees what the lower one does
  if (role !== undefined && !contextSrv.isGrafanaAdmin && (ROLE_RANK.get(contextSrv.user.orgRole) ?? 0) < role) {
    return false;
  }
  return env === undefined || (env === 'onprem') === isOnPrem();
}

const byWeightThenTitle = (a: SettingsDestination, b: SettingsDestination) =>
  (a.weight ?? DEFAULT_WEIGHT) - (b.weight ?? DEFAULT_WEIGHT) || collator.compare(a.title, b.title);

/**
 * A core-owned destination, with the condition under which this user sees it. Kept out of SettingsDestination:
 * plugins never declare it, and the hub resolves it when it builds the list.
 */
export interface ManifestEntry extends SettingsDestination {
  /** Listed only when this holds, for pages the user could open but not save */
  isListed?: () => boolean;
}

export interface DestinationSources {
  /** Core-owned entries: Grafana's own, and those of plugins that declare no `settings` yet */
  manifest: ManifestEntry[];
  /** The installed app plugins, from the app plugin metas */
  apps: AppPluginConfig[];
}

/**
 * Every destination the hub lists, ordered by group then weight. A destination an app declares wins over a
 * manifest entry with the same id; manifest entries for plugins that are not installed are dropped, so the nav
 * reflects the stack and never the deployment list.
 */
export function buildDestinations({ manifest, apps }: DestinationSources): SettingsDestination[] {
  const installed = new Set([CORE_SETTINGS_OWNER, ...apps.map((app) => app.id)]);
  const byId = new Map<string, SettingsDestination>();
  for (const { isListed, ...entry } of manifest) {
    if (installed.has(entry.pluginId) && (isListed?.() ?? true)) {
      byId.set(entry.id, entry);
    }
  }
  // Where a sectioned plugin's pages go: before its sections, then section by section, each in declared order
  const rank = new Map<string, [number, number]>();
  for (const app of apps) {
    // A plugin cannot speak for Grafana's own destinations
    if (app.id === CORE_SETTINGS_OWNER) {
      continue;
    }
    for (const entry of appEntries(app)) {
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

/**
 * The topics and their destinations. Organization preferences is left out: Administration's General group lists it
 * as Default preferences.
 */
export function groupDestinations(
  destinations: SettingsDestination[]
): Array<{ id: SettingsGroupId; destinations: SettingsDestination[] }> {
  const topical = destinations.filter((destination) => destination.id !== ORG_PREFERENCES_DESTINATION_ID);
  return SETTINGS_GROUPS.map((group) => ({
    id: group.id,
    destinations: topical.filter((destination) => destination.group === group.id),
  })).filter((group) => group.destinations.length > 0);
}
