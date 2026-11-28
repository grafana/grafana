import { type IconName } from '@grafana/data';

import { getSearchEntries, parseSettingsSchema } from '../schema';
import { type SettingsDestination, type SettingsSchemaItem, type SettingsSearchEntry, settingsHubUrl } from '../types';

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
  searchText: { title: string; keywords: string; description: string; context: string };
}

function lower(...parts: Array<string | string[] | undefined>): string {
  return parts
    .flat()
    .filter((part): part is string => Boolean(part))
    .join(' ')
    .toLowerCase();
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
  schemas: SettingsSchemaItem[]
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
        description: lower(entry.description),
        context: lower(entry.section),
      },
    });
  }

  // A field is listed under its plugin's form page, not under whichever of the plugin's pages comes last
  const titles = new Map(
    destinations
      .filter((destination) => destination.source.kind === 'schema')
      .map((destination) => [destination.pluginId, destination.title])
  );
  for (const destination of destinations) {
    const groupTitle = getGroupTitle(destination.group);
    const context = destination.sectionTitle
      ? `${destination.pluginName ?? destination.pluginId} · ${destination.sectionTitle}`
      : groupTitle;
    items.push({
      id: destination.id,
      kind: 'destination',
      title: destination.title,
      description: destination.description,
      context,
      url: destinationUrl(destination),
      icon: destination.icon,
      searchText: {
        title: lower(destination.title),
        keywords: lower(destination.keywords, destination.pluginId),
        description: lower(destination.description),
        context: lower(context, groupTitle),
      },
    });
  }

  for (const schema of schemas) {
    const entries: SettingsSearchEntry[] = getSearchEntries(parseSettingsSchema(schema));
    const owner = titles.get(schema.pluginId) ?? schema.name;
    for (const entry of entries) {
      items.push({
        id: `${schema.pluginId}#${entry.fieldKey}`,
        kind: 'field',
        title: entry.label,
        description: entry.description,
        context: entry.sectionTitle ? `${owner} / ${entry.sectionTitle}` : owner,
        url: `${settingsHubUrl(schema.pluginId)}#${entry.fieldKey}`,
        searchText: {
          title: lower(entry.label),
          keywords: lower(entry.keywords, entry.fieldKey),
          description: lower(entry.description),
          context: lower(owner, entry.sectionTitle),
        },
      });
    }
  }

  return items;
}

const collator = new Intl.Collator();

const KIND_RANK: Record<SettingsSearchItem['kind'], number> = { destination: 0, core: 1, field: 2 };

/**
 * Every whitespace-separated term must match somewhere. A title match counts most, then keywords, then the
 * description and context; a whole-word or leading match beats a substring. Pages rank above the fields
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
  if (searchText.keywords.includes(term)) {
    return 6;
  }
  if (searchText.context.includes(term)) {
    return 3;
  }
  return searchText.description.includes(term) ? 2 : 0;
}
