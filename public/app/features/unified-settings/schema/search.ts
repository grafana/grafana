import { type SettingsSearchEntry } from '../types';

import { type SettingsModel } from './model';

/** Search entries and URL hashes address a section as `section:<id>` */
export const SECTION_ANCHOR_PREFIX = 'section:';

/**
 * Index for the overview search: one entry per titled section and one per field. `fieldKey` is the DOM id of the
 * rendered element, so the hub can link `<destination url>#fieldKey`.
 */
export function getSearchEntries(model: SettingsModel): SettingsSearchEntry[] {
  const entries: SettingsSearchEntry[] = [];
  for (const section of model.sections) {
    if (section.title) {
      entries.push({
        pluginId: model.pluginId,
        label: section.title,
        description: section.description,
        fieldKey: `${SECTION_ANCHOR_PREFIX}${section.id}`,
      });
    }
    for (const field of section.fields) {
      entries.push({
        pluginId: model.pluginId,
        label: field.title,
        description: field.description,
        sectionTitle: section.title || undefined,
        keywords: field.keywords.length > 0 ? field.keywords : undefined,
        tags: field.tags.length > 0 ? field.tags : undefined,
        fieldKey: field.key,
      });
    }
  }
  return entries;
}
