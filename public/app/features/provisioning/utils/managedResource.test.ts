import {
  AnnoKeyManagerAllowsEdits,
  AnnoKeyManagerIdentity,
  AnnoKeyManagerKind,
  AnnoKeySourcePath,
  ManagerKind,
} from 'app/features/apiserver/types';

import {
  getManagerIdentity,
  getManagerKind,
  getSourcePath,
  isAppGeneratedResource,
  isItemManagedByRepository,
  isManaged,
  isManagedByRepository,
  isManagedResourceReadOnly,
  isPluginManagedFolder,
  isPluginManagedFolderReadOnly,
  isTopPluginManagedFolder,
  type ManagedResource,
} from './managedResource';

const resource = (annotations?: Record<string, string>): ManagedResource => ({
  metadata: { annotations },
});

describe('managedResource helpers', () => {
  describe('getManagerKind', () => {
    it.each([ManagerKind.Repo, ManagerKind.Terraform, ManagerKind.Kubectl, ManagerKind.Plugin, ManagerKind.ClassicFP])(
      'returns the manager kind when set (%s)',
      (kind) => {
        expect(getManagerKind(resource({ [AnnoKeyManagerKind]: kind }))).toBe(kind);
      }
    );

    it('returns undefined for an unknown manager kind', () => {
      expect(getManagerKind(resource({ [AnnoKeyManagerKind]: 'some-future-manager' }))).toBeUndefined();
    });

    it('returns undefined when not managed', () => {
      expect(getManagerKind(resource())).toBeUndefined();
      expect(getManagerKind({})).toBeUndefined();
    });
  });

  describe('getManagerIdentity', () => {
    it('returns the manager identity when set', () => {
      expect(getManagerIdentity(resource({ [AnnoKeyManagerIdentity]: 'my-repo' }))).toBe('my-repo');
    });
  });

  describe('getSourcePath', () => {
    it('returns the source path when set', () => {
      expect(getSourcePath(resource({ [AnnoKeySourcePath]: 'playlists/foo.json' }))).toBe('playlists/foo.json');
    });

    it('returns undefined when not set', () => {
      expect(getSourcePath(resource())).toBeUndefined();
    });
  });

  describe('isManaged', () => {
    it.each([ManagerKind.Repo, ManagerKind.Terraform, ManagerKind.Kubectl, ManagerKind.Plugin])(
      'returns true for any manager kind (%s)',
      (kind) => {
        expect(isManaged(resource({ [AnnoKeyManagerKind]: kind }))).toBe(true);
      }
    );

    it('returns true for managers not represented by ManagerKind (unknown future kind)', () => {
      expect(isManaged(resource({ [AnnoKeyManagerKind]: 'some-future-manager' }))).toBe(true);
    });

    it('returns false when not managed', () => {
      expect(isManaged(resource())).toBe(false);
    });
  });

  describe('isManagedByRepository', () => {
    it('returns true only for repository-managed resources', () => {
      expect(isManagedByRepository(resource({ [AnnoKeyManagerKind]: ManagerKind.Repo }))).toBe(true);
    });

    it.each([ManagerKind.Terraform, ManagerKind.Kubectl, ManagerKind.Plugin])(
      'returns false for non-repository managers (%s)',
      (kind) => {
        expect(isManagedByRepository(resource({ [AnnoKeyManagerKind]: kind }))).toBe(false);
      }
    );

    it('returns false when not managed', () => {
      expect(isManagedByRepository(resource())).toBe(false);
    });
  });

  describe('isManagedResourceReadOnly', () => {
    it('returns false for repository-managed resources (they have their own edit workflow)', () => {
      expect(isManagedResourceReadOnly(resource({ [AnnoKeyManagerKind]: ManagerKind.Repo }))).toBe(false);
    });

    it('returns true for other managers that do not allow edits', () => {
      expect(isManagedResourceReadOnly(resource({ [AnnoKeyManagerKind]: ManagerKind.Terraform }))).toBe(true);
    });

    it('returns false when the manager allows edits', () => {
      expect(
        isManagedResourceReadOnly(
          resource({ [AnnoKeyManagerKind]: ManagerKind.Terraform, [AnnoKeyManagerAllowsEdits]: 'true' })
        )
      ).toBe(false);
    });

    it('returns false when not managed', () => {
      expect(isManagedResourceReadOnly(resource())).toBe(false);
    });
  });

  describe('isAppGeneratedResource', () => {
    it('returns true for SLO-app generated names', () => {
      expect(isAppGeneratedResource('grafana_slo_app-ih91jevcngaq3n2njghbw')).toBe(true);
      expect(isAppGeneratedResource('grafana_slo_app-')).toBe(true);
    });

    it('returns false for normal names and undefined', () => {
      expect(isAppGeneratedResource('my-dashboard')).toBe(false);
      expect(isAppGeneratedResource('grafana-slo-app-x')).toBe(false); // hyphens, not the underscore prefix
      expect(isAppGeneratedResource(undefined)).toBe(false);
    });
  });

  describe('isPluginManagedFolder', () => {
    it('returns true only for a folder managed by a plugin', () => {
      expect(isPluginManagedFolder({ kind: 'folder', managedBy: ManagerKind.Plugin })).toBe(true);
      expect(isPluginManagedFolder({ kind: 'dashboard', managedBy: ManagerKind.Plugin })).toBe(false);
      expect(isPluginManagedFolder({ kind: 'folder', managedBy: ManagerKind.Repo })).toBe(false);
      expect(isPluginManagedFolder({ kind: 'folder' })).toBe(false);
      expect(isPluginManagedFolder(undefined)).toBe(false);
    });
  });

  describe('isTopPluginManagedFolder', () => {
    const appFolder = { kind: 'folder', managedBy: ManagerKind.Plugin, managerId: 'my-app' };

    it.each([
      { name: 'no parent', parent: undefined },
      { name: 'an unmanaged parent', parent: {} },
      { name: 'a repository-managed parent', parent: { managedBy: ManagerKind.Repo, managerId: 'my-app' } },
      { name: 'a parent of another plugin', parent: { managedBy: ManagerKind.Plugin, managerId: 'other-app' } },
    ])('returns true for a plugin-managed folder with $name', ({ parent }) => {
      expect(isTopPluginManagedFolder(appFolder, parent)).toBe(true);
    });

    it('returns false below a folder of the same plugin, and for anything but a plugin-managed folder', () => {
      expect(isTopPluginManagedFolder(appFolder, appFolder)).toBe(false);
      expect(isTopPluginManagedFolder({ ...appFolder, kind: 'dashboard' })).toBe(false);
      expect(isTopPluginManagedFolder({ kind: 'folder', managedBy: ManagerKind.Repo, managerId: 'repo-1' })).toBe(
        false
      );
    });
  });

  describe('isPluginManagedFolderReadOnly', () => {
    const appFolder = { kind: 'folder', managedBy: ManagerKind.Plugin, managerId: 'my-app' };

    it('returns true only for a plugin-managed folder whose plugin is known not to allow edits', () => {
      expect(isPluginManagedFolderReadOnly({ ...appFolder, managerAllowsEdits: false })).toBe(true);
    });

    it.each([
      { name: 'the plugin allows edits', item: { ...appFolder, managerAllowsEdits: true } },
      { name: 'the value is unknown', item: appFolder },
      { name: 'it is a dashboard', item: { ...appFolder, kind: 'dashboard', managerAllowsEdits: false } },
      {
        name: 'a repository manages the folder',
        item: { kind: 'folder', managedBy: ManagerKind.Repo, managerAllowsEdits: false },
      },
      { name: 'there is no item', item: undefined },
    ])('returns false when $name', ({ item }) => {
      expect(isPluginManagedFolderReadOnly(item)).toBe(false);
    });
  });

  describe('isItemManagedByRepository', () => {
    it('returns true only for repository-managed items', () => {
      expect(isItemManagedByRepository({ managedBy: ManagerKind.Repo })).toBe(true);
    });

    it.each([ManagerKind.Terraform, ManagerKind.Kubectl, ManagerKind.Plugin])(
      'returns false for non-repository managers (%s)',
      (managedBy) => {
        expect(isItemManagedByRepository({ managedBy })).toBe(false);
      }
    );

    it('returns false when not managed or undefined', () => {
      expect(isItemManagedByRepository({})).toBe(false);
      expect(isItemManagedByRepository(undefined)).toBe(false);
    });
  });
});
