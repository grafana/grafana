import { SETTINGS_GROUPS } from '../types';

import { SETTINGS_MANIFEST } from './manifest';

const groupIds = SETTINGS_GROUPS.map((group) => group.id);

describe('SETTINGS_MANIFEST', () => {
  it('has unique ids', () => {
    const ids = SETTINGS_MANIFEST.map((entry) => entry.id);
    expect(ids.filter((id, index) => ids.indexOf(id) !== index)).toEqual([]);
  });

  it.each(SETTINGS_MANIFEST.map((entry) => [entry.id, entry] as const))('%s is well formed', (_id, entry) => {
    expect(entry.id).toBe(`${entry.pluginId}/${entry.pageId}`);
    expect(groupIds).toContain(entry.group);
    expect(entry.title.trim()).not.toBe('');
    // The hub host routes configPage entries at /<pluginId>/<pageId>, so both ids must match.
    if (entry.source.kind === 'configPage') {
      expect(entry.source.configPageId).toBeTruthy();
      expect(entry.source.configPageId).toBe(entry.pageId);
    } else if (entry.source.kind === 'link') {
      expect(entry.source.url).toMatch(/^\/[^/]/);
      expect(entry.source.url).not.toMatch(/[?#\s]/);
    } else {
      throw new Error('the manifest only lists destinations of plugins without a schema');
    }
  });

  it('fills every group', () => {
    for (const id of groupIds) {
      expect(SETTINGS_MANIFEST.some((entry) => entry.group === id)).toBe(true);
    }
  });
});
