import { formatDirectContents, getFolderContents, getFolderIsEmpty } from './utils';

describe('browse-dashboards utils', () => {
  const emptyCounts = { folders: 0, dashboards: 0, librarypanels: 0, alertrules: 0, recordingrules: 0, variables: 0 };

  describe('getFolderIsEmpty', () => {
    it('returns true when there are no remaining resources', () => {
      expect(getFolderIsEmpty(emptyCounts)).toBe(true);
    });

    it.each(['folders', 'dashboards', 'librarypanels', 'alertrules', 'recordingrules', 'variables'] as const)(
      'returns false when there are remaining %s',
      (resource) => {
        expect(getFolderIsEmpty({ ...emptyCounts, [resource]: 1 })).toBe(false);
      }
    );

    it('returns true when a count is lower than the number of selected items', () => {
      expect(getFolderIsEmpty({ ...emptyCounts, folders: -1 })).toBe(true);
    });
  });

  describe('getFolderContents', () => {
    it('subtracts selected folders and dashboards and preserves other resource counts', () => {
      const affected = { ...emptyCounts, folders: 2, dashboards: 3, alertrules: 1 };
      const selectionWithDashboard = {
        folder: { 'folder-a': true },
        dashboard: { 'dashboard-a': true },
      };
      expect(getFolderContents(affected, selectionWithDashboard)).toEqual({
        ...emptyCounts,
        folders: 1,
        dashboards: 2,
        alertrules: 1,
      });
    });

    it('ignores falsy entries when counting selected items', () => {
      const affected = { ...emptyCounts, folders: 1 };
      const selectionWithDeselected = {
        folder: { 'folder-a': true, 'folder-b': false },
        dashboard: {},
      };
      expect(getFolderContents(affected, selectionWithDeselected)).toEqual(emptyCounts);
    });
  });

  describe('formatDirectContents', () => {
    const counts = { ...emptyCounts, dashboards: 2, alertrules: 1 };

    it('lists only nonzero resource counts when there are no subfolders', () => {
      expect(formatDirectContents(counts)).toBe('Direct contents: 2 dashboards and 1 alert rule.');
    });

    it('warns that resources inside subfolders will also be deleted', () => {
      expect(formatDirectContents({ ...counts, folders: 1 })).toBe(
        'Direct contents: 2 dashboards, 1 alert rule, and 1 subfolder. Resources inside subfolders will also be deleted.'
      );
    });
  });
});
