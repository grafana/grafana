import {
  NO_UNSUPPORTED,
  type UnsupportedCounts,
  attachUnsupported,
  computeWarnings,
  folderPathLabels,
  unsupportedFromCounts,
} from './unsupported';

const alertRules = (count: number): UnsupportedCounts => ({ total: count, byKind: [{ key: 'alertrules', count }] });

describe('unsupportedFromCounts', () => {
  it('keeps the kinds the migration cannot move', () => {
    const result = unsupportedFromCounts(
      { folders: 2, dashboards: 5, alertrules: 3, recordingrules: 1, librarypanels: 0 },
      new Set(['dashboards'])
    );

    expect(result).toEqual({
      total: 4,
      byKind: [
        { key: 'alertrules', count: 3 },
        { key: 'recordingrules', count: 1 },
      ],
    });
  });

  it('ignores folders and dashboards', () => {
    expect(unsupportedFromCounts({ folders: 4, dashboards: 9 }, new Set())).toEqual(NO_UNSUPPORTED);
  });

  it('does not report a kind the instance can migrate', () => {
    const counts = { librarypanels: 2, alertrules: 1 };

    expect(unsupportedFromCounts(counts, new Set(['librarypanels']))).toEqual(alertRules(1));
    expect(unsupportedFromCounts(counts, new Set()).byKind.map((kind) => kind.key)).toEqual([
      'alertrules',
      'librarypanels',
    ]);
  });
});

describe('attachUnsupported', () => {
  const rows = [
    { uid: 'a', title: 'A' },
    { uid: 'b', title: 'B' },
    { uid: 'c', title: 'C' },
  ];

  it('puts the warning and the folder’s own unsupported resources on its row', () => {
    const result = attachUnsupported(rows, new Map([['a', 'unsupported' as const]]), new Map([['a', alertRules(2)]]));

    expect(result[0]).toEqual({ uid: 'a', title: 'A', warning: 'unsupported', unsupportedResources: alertRules(2) });
  });

  it('gives a folder that is only flagged because of its parent a warning and no resources', () => {
    const result = attachUnsupported(rows, new Map([['b', 'parent' as const]]), new Map());

    expect(result[1].warning).toBe('parent');
    expect(result[1].unsupportedResources).toBeUndefined();
  });

  it('returns a row with neither as it is', () => {
    const result = attachUnsupported(rows, new Map([['a', 'parent' as const]]), new Map());

    expect(result[2]).toBe(rows[2]);
  });

  it('does not change the rows it is given', () => {
    attachUnsupported(rows, new Map([['a', 'parent' as const]]), new Map([['a', alertRules(1)]]));

    expect(rows[0]).toEqual({ uid: 'a', title: 'A' });
  });
});

describe('folderPathLabels', () => {
  const folders = [
    { uid: 'users', title: 'Users' },
    { uid: 'bob', title: 'bob', parentUid: 'users' },
    { uid: 'misc', title: 'misc', parentUid: 'bob' },
    { uid: 'other-misc', title: 'misc' },
  ];

  it('names a folder by its path from the top, so equal titles can be told apart', () => {
    expect(folderPathLabels(['misc', 'other-misc'], folders)).toEqual(['Users / bob / misc', 'misc']);
  });

  it('keeps the order it is given', () => {
    expect(folderPathLabels(['bob', 'users'], folders)).toEqual(['Users / bob', 'Users']);
  });

  it('names a folder that is not in the list by its uid', () => {
    expect(folderPathLabels(['gone'], folders)).toEqual(['gone']);
  });

  it('survives a cyclic parent reference', () => {
    const cycle = [
      { uid: 'x', title: 'X', parentUid: 'y' },
      { uid: 'y', title: 'Y', parentUid: 'x' },
    ];

    expect(folderPathLabels(['x'], cycle)).toEqual(['Y / X']);
  });
});

describe('computeWarnings', () => {
  // FolderA
  //   FolderSubA   (holds an alert rule)
  //   FolderSubB
  // FolderB
  //   FolderSubC
  const folders = [
    { uid: 'A' },
    { uid: 'SubA', parentUid: 'A' },
    { uid: 'SubB', parentUid: 'A' },
    { uid: 'B' },
    { uid: 'SubC', parentUid: 'B' },
  ];

  it('flags a folder, and its ancestors, that holds unsupported resources', () => {
    const warnings = computeWarnings(folders, new Map([['SubA', alertRules(1)]]));

    expect(warnings.get('SubA')).toBe('unsupported');
    expect(warnings.get('A')).toBe('unsupported');
  });

  it('flags a clean subfolder because its parent holds unsupported resources', () => {
    const warnings = computeWarnings(folders, new Map([['SubA', alertRules(1)]]));

    expect(warnings.get('SubB')).toBe('parent');
  });

  it('leaves unrelated folders unflagged', () => {
    const warnings = computeWarnings(folders, new Map([['SubA', alertRules(1)]]));

    expect(warnings.has('B')).toBe(false);
    expect(warnings.has('SubC')).toBe(false);
  });

  it('flags nothing when no folder holds unsupported resources', () => {
    expect(computeWarnings(folders, new Map()).size).toBe(0);
  });

  it('flags a folder that holds unsupported resources only in a deeper subfolder', () => {
    const deep = [{ uid: 'Top' }, { uid: 'Mid', parentUid: 'Top' }, { uid: 'Leaf', parentUid: 'Mid' }];

    const warnings = computeWarnings(deep, new Map([['Leaf', alertRules(1)]]));

    expect(warnings.get('Top')).toBe('unsupported');
    expect(warnings.get('Mid')).toBe('unsupported');
    expect(warnings.get('Leaf')).toBe('unsupported');
  });

  it('flags a parent for a subfolder that is not in the migrate tree', () => {
    // 'Hidden' holds only unsupported resources, so the migrate tree has no row for it. It still
    // has to flag the folder above it.
    const warnings = computeWarnings(
      [{ uid: 'P' }, { uid: 'Hidden', parentUid: 'P' }],
      new Map([['Hidden', alertRules(4)]])
    );

    expect(warnings.get('P')).toBe('unsupported');
  });

  it('treats a folder whose parent is unknown as a root', () => {
    const warnings = computeWarnings([{ uid: 'Orphan', parentUid: 'gone' }], new Map([['Orphan', alertRules(1)]]));

    expect(warnings.get('Orphan')).toBe('unsupported');
  });

  it('survives a cyclic parent reference', () => {
    const warnings = computeWarnings(
      [
        { uid: 'X', parentUid: 'Y' },
        { uid: 'Y', parentUid: 'X' },
      ],
      new Map([['X', alertRules(1)]])
    );

    expect(warnings.get('X')).toBe('unsupported');
  });
});
