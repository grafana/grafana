import { OrgRole } from '@grafana/data';
import { contextSrv } from 'app/core/services/context_srv';

import { isSafeResourceRef } from '../safe';
import { CORE_SETTINGS_OWNER, SETTINGS_GROUPS } from '../types';

import { buildDestinations } from './destinations';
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
    } else if (entry.source.kind === 'resource') {
      expect(isSafeResourceRef(entry.source)).toBe(true);
    } else {
      throw new Error('a schema form is declared in the plugin.json of its plugin, not in the manifest');
    }
  });

  it("lists Grafana's own org preferences as an App Platform object", () => {
    expect(SETTINGS_MANIFEST.find((entry) => entry.pluginId === CORE_SETTINGS_OWNER)?.source).toMatchObject({
      kind: 'resource',
      group: 'preferences.grafana.app',
      version: 'v1',
      resource: 'preferences',
      name: 'namespace',
      namespaced: true,
    });
  });

  it('lists org preferences only to org admins, who are the ones the preferences API lets save them', () => {
    const originalUser = contextSrv.user;
    const coreIds = (orgRole: OrgRole, isGrafanaAdmin = false) => {
      contextSrv.user = { ...originalUser, orgRole, isGrafanaAdmin };
      return buildDestinations({ manifest: SETTINGS_MANIFEST, apps: [] }).map((destination) => destination.id);
    };
    try {
      expect(coreIds(OrgRole.Admin)).toContain(`${CORE_SETTINGS_OWNER}/org-preferences`);
      expect(coreIds(OrgRole.Editor)).not.toContain(`${CORE_SETTINGS_OWNER}/org-preferences`);
      expect(coreIds(OrgRole.Viewer, true)).not.toContain(`${CORE_SETTINGS_OWNER}/org-preferences`);
    } finally {
      contextSrv.user = originalUser;
    }
  });

  it('fills every group', () => {
    for (const id of groupIds) {
      expect(SETTINGS_MANIFEST.some((entry) => entry.group === id)).toBe(true);
    }
  });
});
