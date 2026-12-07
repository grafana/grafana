import { type IconName, locationUtil } from '@grafana/data';
import { type SettingsSchema } from '@grafana/runtime/internal';

import { getSearchEntries, parseSettingsSchema } from '../schema';
import { type SettingsDestination, type SettingsSearchEntry, settingsHubUrl } from '../types';

import { destinationUrl } from './destinations';
import { getGroupTitle } from './navNodes';

export interface SettingsSearchItem {
  id: string;
  kind: 'core' | 'destination' | 'field';
  title: string;
  description?: string;
  /** Where it lives: the topic or section, and the plugin, for orientation in a result list */
  context: string;
  url: string;
  icon?: IconName;
  /** The plugin's name, then the setting's own tags */
  tags?: string[];
  searchText: { title: string; keywords: string; tags: string; description: string; context: string };
}

function lower(...parts: Array<string | string[] | undefined>): string {
  return parts
    .flat()
    .filter((part): part is string => Boolean(part))
    .join(' ')
    .toLowerCase();
}

// A tag that differs only in case is listed once, as the first one written
export function uniqueTags(tags: Array<string | undefined>): string[] | undefined {
  const seen = new Set<string>();
  const unique = tags.filter((tag): tag is string => {
    if (!tag || seen.has(tag.toLowerCase())) {
      return false;
    }
    seen.add(tag.toLowerCase());
    return true;
  });
  return unique.length > 0 ? unique : undefined;
}

export interface CoreSettingsEntry {
  id: string;
  title: string;
  description?: string;
  section: string;
  url: string;
  icon?: IconName;
}

export function buildSearchIndex(
  core: CoreSettingsEntry[],
  destinations: SettingsDestination[],
  schemas: SettingsSchema[]
): SettingsSearchItem[] {
  const items: SettingsSearchItem[] = [];

  for (const entry of core) {
    items.push({
      id: `core/${entry.id}`,
      kind: 'core',
      title: entry.title,
      description: entry.description,
      context: entry.section,
      url: entry.url,
      icon: entry.icon,
      searchText: {
        title: lower(entry.title),
        keywords: '',
        tags: '',
        description: lower(entry.description),
        context: lower(entry.section),
      },
    });
  }

  // A field is listed under its plugin's form page, not under whichever of the plugin's pages comes last. A schema
  // whose plugin lists no form has no page to link its fields to, so it stays out of search
  const forms = new Map(
    destinations
      .filter((destination) => destination.source.kind === 'schema')
      .map((destination) => [destination.pluginId, destination])
  );
  // A destination Administration already lists (Default preferences) is that core entry, found by its keywords too
  const coreByUrl = new Map(items.map((item) => [locationUtil.stripBaseFromUrl(item.url), item]));
  for (const destination of destinations) {
    const known = coreByUrl.get(destinationUrl(destination));
    if (known) {
      known.searchText.keywords = lower(known.searchText.keywords, destination.keywords);
      continue;
    }
    const groupTitle = getGroupTitle(destination.group);
    const context = destination.sectionTitle
      ? `${destination.pluginName ?? destination.pluginId} · ${destination.sectionTitle}`
      : groupTitle;
    const tags = uniqueTags([destination.pluginName]);
    items.push({
      id: destination.id,
      kind: 'destination',
      title: destination.title,
      description: destination.description,
      context,
      url: destinationUrl(destination),
      icon: destination.icon,
      tags,
      searchText: {
        title: lower(destination.title),
        keywords: lower(destination.keywords, destination.pluginId),
        tags: lower(tags),
        description: lower(destination.description),
        context: lower(context, groupTitle),
      },
    });
  }

  for (const schema of schemas) {
    const pluginId = schema.spec.pluginId;
    const form = forms.get(pluginId);
    if (form === undefined) {
      continue;
    }
    const owner = form.title;
    const entries: SettingsSearchEntry[] = getSearchEntries(parseSettingsSchema(schema));
    for (const entry of entries) {
      const tags = uniqueTags([form.pluginName, ...(entry.tags ?? [])]);
      items.push({
        id: `${pluginId}#${entry.fieldKey}`,
        kind: 'field',
        title: entry.label,
        description: entry.description,
        context: entry.sectionTitle ? `${owner} / ${entry.sectionTitle}` : owner,
        url: `${settingsHubUrl(pluginId)}#${entry.fieldKey}`,
        tags,
        searchText: {
          title: lower(entry.label),
          keywords: lower(entry.keywords, entry.fieldKey),
          tags: lower(tags),
          description: lower(entry.description),
          context: lower(owner, entry.sectionTitle),
        },
      });
    }
  }

  return disambiguate(items);
}

/**
 * Two results that read the same (the same title under the same context) are told apart: fields by their key,
 * other entries by the plugin or URL they lead to. Only the colliding ones change.
 */
function disambiguate(items: SettingsSearchItem[]): SettingsSearchItem[] {
  const counts = new Map<string, number>();
  const keyOf = (item: SettingsSearchItem) => `${item.title}\u0000${item.context}`;
  for (const item of items) {
    counts.set(keyOf(item), (counts.get(keyOf(item)) ?? 0) + 1);
  }
  return items.map((item) => {
    if ((counts.get(keyOf(item)) ?? 0) < 2) {
      return item;
    }
    const suffix = item.kind === 'field' ? item.id.slice(item.id.indexOf('#') + 1) : item.url;
    return { ...item, context: `${item.context} · ${suffix}` };
  });
}

const collator = new Intl.Collator();

const KIND_RANK: Record<SettingsSearchItem['kind'], number> = { destination: 0, core: 1, field: 2 };

/**
 * Every whitespace-separated term must match somewhere. A title match counts most, then tags, then keywords, then
 * the description and context; a whole-word or leading match beats a substring. Pages rank above the fields
 * inside them at equal score.
 */
export function searchSettings(index: SettingsSearchItem[], query: string, limit = 60): SettingsSearchItem[] {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (terms.length === 0) {
    return [];
  }

  const scored: Array<{ item: SettingsSearchItem; score: number }> = [];
  for (const item of index) {
    let total = 0;
    for (const term of terms) {
      const termScore = scoreTerm(item, term);
      if (termScore === 0) {
        total = 0;
        break;
      }
      total += termScore;
    }
    if (total > 0) {
      scored.push({ item, score: total });
    }
  }

  return scored
    .sort(
      (a, b) =>
        b.score - a.score ||
        KIND_RANK[a.item.kind] - KIND_RANK[b.item.kind] ||
        collator.compare(a.item.title, b.item.title)
    )
    .slice(0, limit)
    .map(({ item }) => item);
}

function scoreTerm({ searchText }: SettingsSearchItem, term: string): number {
  if (searchText.title.startsWith(term)) {
    return 10;
  }
  if (searchText.title.includes(term)) {
    return 8;
  }
  if (searchText.tags.includes(term)) {
    return 7;
  }
  if (searchText.keywords.includes(term)) {
    return 6;
  }
  if (searchText.context.includes(term)) {
    return 3;
  }
  return searchText.description.includes(term) ? 2 : 0;
}
