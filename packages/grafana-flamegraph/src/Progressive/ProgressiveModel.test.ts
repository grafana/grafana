import { createTheme } from '@grafana/data';

import { type ProgressiveDataContainer } from './ProgressiveDataContainer';
import { BATCH_DEPTH, MAX_NOTIFY_DELAY, MAX_TREE_REQUESTS, ProgressiveModel } from './ProgressiveModel';
import { FakeSource, flush, fnode, seedFrame, type SeedNode } from './testHelpers';

const theme = createTheme();

function chain(names: string[], value: number, bucket: number): SeedNode {
  const [name, ...rest] = names;
  if (!rest.length) {
    return { name, value, self: value - bucket, children: [{ name: 'other', value: bucket, self: bucket }] };
  }
  return { name, value, self: 0, children: [chain(rest, value, bucket)] };
}

const deepSeed: SeedNode = {
  name: 'total',
  value: 100,
  self: 0,
  children: [
    chain(['x1', 'x2', 'x3', 'x4', 'x5'], 60, 20),
    chain(['y1', 'y2', 'y3', 'y4', 'y5', 'y6'], 30, 10),
    { name: 'other', value: 10, self: 10 },
  ],
};

const wideSeed: SeedNode = {
  name: 'total',
  value: 10 * (MAX_TREE_REQUESTS + 1),
  self: 0,
  children: Array.from({ length: MAX_TREE_REQUESTS + 1 }, (_, i) =>
    chain(
      ['1', '2', '3', '4', '5'].map((level) => `b${i}.${level}`),
      10,
      5
    )
  ),
};

const singleBranchSeed: SeedNode = {
  name: 'total',
  value: 60,
  self: 0,
  children: [chain(['x1', 'x2', 'x3', 'x4', 'x5'], 60, 20)],
};

function setup(seed: SeedNode = deepSeed, diff = false) {
  const source = new FakeSource();
  const model = ProgressiveModel.create(seedFrame(seed, diff), source)!;
  const unsubscribe = model.subscribe(() => {});
  const container = () => model.getContainer({ collapsing: false }, theme);
  return { source, model, container, unsubscribe };
}

function unresolvedRows(container: ProgressiveDataContainer) {
  const rows = [];
  for (let i = 0; i < container.data.fields[0].values.length; i++) {
    if (container.isUnresolvedRow(i)) {
      rows.push({ index: i, weight: container.getValue(i) });
    }
  }
  return rows;
}

function markerParents(container: ProgressiveDataContainer) {
  return unresolvedRows(container).map(({ index }) => {
    const item = container.getItem(index)!;
    return container.getLabel(item.parents![0].itemIndexes[0]);
  });
}

describe('ProgressiveModel', () => {
  it('is not created for complete profiles', () => {
    const source = new FakeSource();
    const complete = { name: 'total', value: 10, self: 0, children: [{ name: 'a', value: 10, self: 10 }] };
    expect(ProgressiveModel.create(seedFrame(complete), source)).toBeUndefined();
  });

  it('shows the truncated seed with unresolved regions', () => {
    const { container } = setup();
    expect(markerParents(container())).toEqual(['x5', 'y6', 'total']);
  });

  it('waits for a subscription before requesting', () => {
    const source = new FakeSource();
    const model = ProgressiveModel.create(seedFrame(deepSeed), source)!;
    const container = model.getContainer({ collapsing: false }, theme);

    container.reportUnresolved('view', unresolvedRows(container));
    expect(source.requests).toHaveLength(0);

    model.subscribe(() => {});
    expect(source.requests.length).toBeGreaterThan(0);
  });

  it('loads unresolved regions in batches that start at multiples of BATCH_DEPTH levels', () => {
    const { source, container } = setup();

    container().reportUnresolved('view', unresolvedRows(container()));

    expect(source.requests).toEqual([
      { selection: 'rootPath', path: ['x1', 'x2', 'x3', 'x4'], direction: 'callees', depth: BATCH_DEPTH },
      { selection: 'rootPath', path: [], direction: 'callees', depth: BATCH_DEPTH },
      { selection: 'rootPath', path: ['y1', 'y2', 'y3', 'y4'], direction: 'callees', depth: BATCH_DEPTH },
    ]);
  });

  it('loads regions below the bottom of a batch from their own node', () => {
    const names = (prefix: string, length: number) => Array.from({ length }, (_, i) => `${prefix}${i + 1}`);
    const { source, container } = setup({
      name: 'total',
      value: 100,
      self: 0,
      children: [chain(names('s', BATCH_DEPTH - 1), 50, 10), chain(names('d', BATCH_DEPTH), 50, 10)],
    });

    container().reportUnresolved('view', unresolvedRows(container()));

    expect(source.requests).toEqual([
      { selection: 'rootPath', path: [], direction: 'callees', depth: BATCH_DEPTH },
      { selection: 'rootPath', path: names('d', BATCH_DEPTH), direction: 'callees', depth: BATCH_DEPTH },
    ]);
  });

  it('keeps at most MAX_TREE_REQUESTS tree requests in flight and drops demand nobody has anymore', async () => {
    const { source, container } = setup(wideSeed);

    container().reportUnresolved('view', unresolvedRows(container()));
    expect(source.pending).toHaveLength(MAX_TREE_REQUESTS);

    container().reportUnresolved('view', []);
    const [first, ...running] = source.pending.map((p) => p.request.path);
    await source.respond(first, { left: { callees: fnode(first[first.length - 1], 10, 0, [], true) } });

    expect(source.pending.map((p) => p.request.path)).toEqual(running);
  });

  it('notifies once for tree responses that arrive while others are in flight', async () => {
    jest.useFakeTimers();
    try {
      const source = new FakeSource();
      const model = ProgressiveModel.create(seedFrame(wideSeed), source)!;
      let notifications = 0;
      model.subscribe(() => notifications++);
      const container = () => model.getContainer({ collapsing: false }, theme);
      container().reportUnresolved('view', unresolvedRows(container()));
      container().reportUnresolved('view', []);
      const paths = source.pending.map((p) => p.request.path);
      const respond = (path: string[]) =>
        source.respond(path, { left: { callees: fnode(path[path.length - 1], 10, 0, [], true) } });

      await respond(paths[0]);
      jest.advanceTimersByTime(MAX_NOTIFY_DELAY - 1);
      expect(notifications).toBe(0);
      jest.advanceTimersByTime(1);
      expect(notifications).toBe(1);

      for (const path of paths.slice(1, -1)) {
        await respond(path);
      }
      jest.advanceTimersByTime(0);
      expect(notifications).toBe(1);
      await respond(paths[paths.length - 1]);
      jest.advanceTimersByTime(0);
      expect(notifications).toBe(2);
      expect(model.revision).toBe(paths.length);
    } finally {
      jest.useRealTimers();
    }
  });

  it('maps rows of the previous revision to the next one', async () => {
    const { source, model } = setup();
    const container = () => model.getContainer({ collapsing: true }, theme);
    container().reportUnresolved('view', unresolvedRows(container()));
    const previous = container();
    const x5Marker = unresolvedRows(previous)[0].index;
    await source.respond(['x1', 'x2', 'x3', 'x4'], {
      left: { callees: fnode('x4', 60, 0, [fnode('x5', 60, 40, [fnode('z', 20, 20)])]) },
    });
    const next = container();
    const rows = (c: ProgressiveDataContainer) => c.data.fields[0].values.length;

    for (let i = 0; i < rows(next); i++) {
      expect(next.getIndex(next.getKey(i)!)).toBe(i);
    }
    for (let i = 0; i < rows(previous); i++) {
      if (previous.isUnresolvedRow(i)) {
        continue;
      }
      const found = next.findItem(previous, previous.getItem(i)!)!;
      expect(next.getKey(found.itemIndexes[0])).toBe(previous.getKey(i));
    }
    const x5 = next.findItem(previous, previous.getItem(x5Marker)!)!;
    expect(next.getLabel(x5.itemIndexes[0])).toBe('x5');

    const expanded = previous.getCollapsedMap().setAllCollapsedStatus(false);
    const carried = next.carryCollapsedState(previous, expanded);
    expect([...next.getCollapsedMap().values()].some((config) => config.collapsed)).toBe(true);
    expect([...carried.values()].every((config) => !config.collapsed)).toBe(true);
  });

  it('merges responses into a new revision', async () => {
    const { source, model, container } = setup();
    container().reportUnresolved('view', unresolvedRows(container()));
    const before = model.revision;

    await source.respond([], {
      left: {
        callees: fnode('', 100, 0, [
          fnode('x1', 60, 0, [fnode('x2', 60, 0, [fnode('x3', 60, 0, [fnode('x4', 60, 0, [], true)])])]),
          fnode('y1', 30, 0, [fnode('y2', 30, 0, [fnode('y3', 30, 0, [fnode('y4', 30, 0, [], true)])])]),
          fnode('w', 10, 10),
        ]),
      },
    });

    expect(model.revision).toBe(before + 1);
    const labels = container()
      .getLevels()[1]
      .map((item) => container().getLabel(item.itemIndexes[0]));
    expect(labels).toEqual(['x1', 'y1', 'w']);
    expect(markerParents(container())).toEqual(['x5', 'y6']);
  });

  it('does not retry failed branches automatically, but on explicit loads', async () => {
    const { source, model, container } = setup(singleBranchSeed);
    container().reportUnresolved('view', unresolvedRows(container()));

    await source.fail(['x1', 'x2', 'x3', 'x4']);
    container().reportUnresolved('view', unresolvedRows(container()));
    expect(source.requests.filter((r) => r.path.join() === 'x1,x2,x3,x4')).toHaveLength(1);

    const x5 = model.root.children[0].children[0].children[0].children[0].children[0];
    const loaded = model.load({ node: x5, tree: 'root' });
    await source.respond(['x1', 'x2', 'x3', 'x4', 'x5'], {
      left: { callees: fnode('x5', 60, 40, [fnode('z', 20, 20)]) },
    });

    expect(await loaded).toBe(true);
    expect(x5.covered).toBe(true);
  });

  it('drops explicit loads that are abandoned before they start', async () => {
    const { source, model, container } = setup(wideSeed);
    container().reportUnresolved('view', unresolvedRows(container()));
    expect(source.pending).toHaveLength(MAX_TREE_REQUESTS);
    const started = source.requests.map((r) => r.path.join('/'));

    let queued = model.root.children[MAX_TREE_REQUESTS];
    while (queued.children.length) {
      queued = queued.children[0];
    }
    const loads = new AbortController();
    const loaded = model.load({ node: queued, tree: 'root' }, loads.signal);
    container().reportUnresolved('view', []);
    loads.abort();

    expect(await loaded).toBe(false);
    const [first] = source.pending.map((p) => p.request.path);
    await source.respond(first, { left: { callees: fnode(first[first.length - 1], 10, 0, [], true) } });
    expect(source.requests.map((r) => r.path.join('/'))).toEqual(started);
  });

  it('retries a failed branch automatically after an explicit retry', async () => {
    const { source, model, container } = setup(singleBranchSeed);
    container().reportUnresolved('view', unresolvedRows(container()));
    await source.fail(['x1', 'x2', 'x3', 'x4']);

    const x2 = model.root.children[0].children[0];
    model.retry({ node: x2, tree: 'root' });
    container().reportUnresolved('view', unresolvedRows(container()));

    expect(source.requests.filter((r) => r.path.join() === 'x1,x2,x3,x4')).toHaveLength(2);
  });

  it('ignores responses after the last subscriber is gone', async () => {
    const { source, model, container, unsubscribe } = setup();
    container().reportUnresolved('view', unresolvedRows(container()));
    const root = source.find([])!;

    unsubscribe();

    expect(root.signal.aborted).toBe(true);
    root.resolve({
      left: { callees: fnode('', 100, 0, [fnode('x1', 60, 60), fnode('y1', 30, 30), fnode('z', 10, 10)]) },
    });
    await flush();
    expect(model.revision).toBe(0);
    expect(model.root.covered).toBe(false);
  });

  it('loads callers and callees of a function and refines callers root-first', async () => {
    const { source, model, container } = setup();

    model.requestChain('x4');
    expect(source.requests).toEqual([
      { selection: 'functionChain', path: ['x4'], direction: 'both', depth: BATCH_DEPTH },
    ]);

    await source.respond(['x4'], {
      left: {
        callees: fnode('x4', 60, 0, [fnode('x5', 60, 60)]),
        callers: fnode('x4', 60, 0, [fnode('x3', 60, 0, [fnode('x2', 40, 0, [], true), fnode('q', 20, 0, [], true)])]),
      },
    });

    const [callers, callees] = container().getSandwichLevels('x4');
    expect(callees[0].map((item) => container().getLabel(item.itemIndexes[0]))).toEqual(['x4']);
    const target = callers[callers.length - 1][0];
    expect(container().getLabel(target.itemIndexes[0])).toBe('x4');
    expect(target.parents!.map((item) => container().getLabel(item.itemIndexes[0]))).toEqual(['x3']);

    container().reportUnresolved(
      'sandwich',
      unresolvedRows(container()).filter(({ index }) => index >= container().data.length)
    );

    expect(source.requests).toContainEqual({
      selection: 'functionChain',
      path: ['x2', 'x3', 'x4'],
      direction: 'callers',
      depth: BATCH_DEPTH,
    });
  });

  it('shows nothing for functions without samples', async () => {
    const { source, model, container } = setup();
    model.requestChain('missing');
    await source.respond(['missing'], { left: { callees: null, callers: null } });

    expect(container().getSandwichLevels('missing')).toEqual([[], []]);
  });

  it('loads the function table once', async () => {
    const { source, model, container } = setup();
    source.functionsResult = { left: { total: 100, functions: [{ name: 'hidden', self: 5, total: 5 }] } };

    model.requestFunctions();
    model.requestFunctions();
    await Promise.resolve();

    expect(source.functionRequests).toBe(1);
    expect(container().getFunctionTable()?.left.functions[0].name).toBe('hidden');
    expect(container().getUniqueLabels()).toContain('hidden');
  });
});
