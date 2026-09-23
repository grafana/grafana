import { FlameGraphDataContainer } from '../FlameGraph/dataTransform';

import { fnode, seedFrame, type SeedNode } from './testHelpers';
import { importSeed, mergeProjection, type TreeNode } from './tree';

const seed: SeedNode = {
  name: 'total',
  value: 100,
  self: 0,
  children: [
    {
      name: 'a',
      value: 60,
      self: 10,
      children: [
        { name: 'b', value: 30, self: 30 },
        { name: 'other', value: 20, self: 20 },
      ],
    },
    { name: 'c', value: 30, self: 30 },
    { name: 'other', value: 10, self: 10 },
  ],
};

function load(node: SeedNode, diff = false) {
  return importSeed(new FlameGraphDataContainer(seedFrame(node, diff), { collapsing: false }))!;
}

function child(node: TreeNode, name: string) {
  return node.children.find((c) => c.name === name)!;
}

function summary(node: TreeNode) {
  const { name, total, self, totalRight, selfRight, covered, exact } = node;
  return { name, total, self, totalRight, selfRight, covered, exact, children: node.children.map((c) => c.name) };
}

describe('importSeed', () => {
  it('drops truncation buckets and keeps their weight as remainder', () => {
    const { root, truncated } = load(seed);

    expect(truncated).toBe(true);
    expect(root.children.map((c) => c.name)).toEqual(['a', 'c']);
    expect(root.remainder()).toEqual([10, 0]);
    expect(child(root, 'a').remainder()).toEqual([20, 0]);
    expect(root.covered).toBe(false);
    expect(child(root, 'a').covered).toBe(false);
  });

  it('does not report complete profiles as truncated', () => {
    const { truncated } = load({ name: 'total', value: 10, self: 0, children: [{ name: 'a', value: 10, self: 10 }] });
    expect(truncated).toBe(false);
  });

  it('keeps diff values of both sides', () => {
    const { root } = load(
      {
        name: 'total',
        value: 10,
        self: 0,
        valueRight: 20,
        selfRight: 0,
        children: [
          { name: 'a', value: 10, self: 10, valueRight: 5, selfRight: 5 },
          { name: 'other', value: 0, self: 0, valueRight: 15, selfRight: 15 },
        ],
      },
      true
    );
    expect(root.remainder()).toEqual([0, 15]);
    expect(child(root, 'a').totalRight).toBe(5);
  });
});

describe('mergeProjection', () => {
  const rootBatch = () =>
    fnode('', 100, 0, [fnode('a', 62, 10, [], true), fnode('c', 28, 28, [], false), fnode('d', 10, 10, [], false)]);

  it('replaces values and child membership within the batch depth', () => {
    const { root } = load(seed);

    expect(mergeProjection(root, rootBatch(), undefined, 1, false, '')).toBe(true);

    expect(root.covered).toBe(true);
    expect(root.children.map((c) => c.name)).toEqual(['a', 'c', 'd']);
    const a = child(root, 'a');
    expect(summary(a)).toMatchObject({ total: 62, self: 10, exact: true, covered: false });
    expect(a.children.map((c) => c.name)).toEqual(['b']);
    expect(a.remainder()).toEqual([22, 0]);
    expect(summary(child(root, 'c'))).toMatchObject({ total: 28, covered: true });
    expect(summary(child(root, 'd'))).toMatchObject({ total: 10, covered: true });
  });

  it('prunes children that the authoritative list excludes', () => {
    const { root } = load(seed);
    const c = child(root, 'c');

    mergeProjection(root, fnode('', 100, 0, [fnode('a', 100, 10, [], true)]), undefined, 1, false, '');

    expect(root.children.map((n) => n.name)).toEqual(['a']);
    expect(c.isAttachedTo(root)).toBe(false);
  });

  it('drops known children that no longer fit into the exact values', () => {
    const { root } = load(seed);

    mergeProjection(root, fnode('', 100, 0, [fnode('a', 25, 10, [], true)]), undefined, 1, false, '');

    const a = child(root, 'a');
    expect(summary(a).children).toEqual([]);
    expect(a.remainder()).toEqual([15, 0]);
  });

  it('keeps deeper confirmed children when a shallower projection arrives later', () => {
    const { root } = load(seed);
    const a = child(root, 'a');

    mergeProjection(a, fnode('a', 62, 10, [fnode('b', 30, 30), fnode('e', 22, 22)]), undefined, 2, false, 'a');
    mergeProjection(root, rootBatch(), undefined, 1, false, '');

    expect(a.covered).toBe(true);
    expect(a.children.map((c) => c.name)).toEqual(['b', 'e']);
    expect(a.remainder()).toEqual([0, 0]);
  });

  it('is idempotent', () => {
    const { root } = load(seed);
    mergeProjection(root, rootBatch(), undefined, 1, false, '');
    const snapshot = JSON.stringify(serialize(root));

    mergeProjection(root, rootBatch(), undefined, 1, false, '');

    expect(JSON.stringify(serialize(root))).toBe(snapshot);
  });

  it('aligns diff sides by name and keeps one-sided nodes', () => {
    const { root } = load(
      {
        name: 'total',
        value: 10,
        self: 0,
        valueRight: 20,
        selfRight: 0,
        children: [{ name: 'other', value: 10, self: 10, valueRight: 20, selfRight: 20 }],
      },
      true
    );

    mergeProjection(root, fnode('', 10, 0, [fnode('a', 10, 10)]), fnode('', 20, 0, [fnode('b', 20, 20)]), 1, true, '');

    expect(summary(child(root, 'a'))).toMatchObject({ total: 10, totalRight: 0, covered: true });
    expect(summary(child(root, 'b'))).toMatchObject({ total: 0, totalRight: 20, covered: true });
    expect(root.remainder()).toEqual([0, 0]);
  });

  it('treats an absent side as empty', () => {
    const { root } = load(
      {
        name: 'total',
        value: 10,
        self: 0,
        valueRight: 0,
        selfRight: 0,
        children: [{ name: 'other', value: 10, self: 10 }],
      },
      true
    );

    expect(mergeProjection(root, fnode('', 10, 0, [fnode('a', 10, 10)]), null, 1, true, '')).toBe(true);
    expect(summary(child(root, 'a'))).toMatchObject({ total: 10, totalRight: 0 });
  });

  it('rejects projections that do not fit the target', () => {
    const { root } = load(seed);
    const before = JSON.stringify(serialize(root));

    expect(mergeProjection(root, fnode('x', 100, 0), undefined, 1, false, '')).toBe(false);
    expect(mergeProjection(root, null, undefined, 1, false, '')).toBe(false);
    expect(
      mergeProjection(root, fnode('', 100, 0, [fnode('a', 50, 50), fnode('a', 50, 50)]), undefined, 1, false, '')
    ).toBe(false);

    expect(JSON.stringify(serialize(root))).toBe(before);
  });
});

function serialize(node: TreeNode): unknown {
  return {
    name: node.name,
    total: node.total,
    self: node.self,
    covered: node.covered,
    children: node.children.map(serialize),
  };
}
