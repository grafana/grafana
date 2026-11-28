import { type SettingsSearchEntry } from '../types';

import { type SettingsModel } from './model';

export function sectionAnchor(sectionId: string): string {
  return `section:${sectionId}`;
}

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
        fieldKey: sectionAnchor(section.id),
      });
    }
    for (const field of section.fields) {
      entries.push({
        pluginId: model.pluginId,
        label: field.title,
        description: field.description,
        sectionTitle: section.title || undefined,
        keywords: field.keywords.length > 0 ? field.keywords : undefined,
        fieldKey: field.key,
      });
    }
  }
  return entries;
}
