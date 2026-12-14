import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ReactElement, useRef } from 'react';

import { createTheme } from '@grafana/data';
import { mockBoundingClientRect } from '@grafana/test-utils';

import FlameGraphContainer from '../FlameGraphContainer';
import { PIXELS_PER_LEVEL, UNRESOLVED_REPORT_DELAY } from '../constants';

import { FakeSource, flush, flushTimersWith, fnode, seedFrame, type SeedNode } from './testHelpers';

jest.mock('@grafana/assistant', () => ({
  useAssistant: jest.fn().mockReturnValue({ isLoading: false, isAvailable: false, openAssistant: undefined }),
  createAssistantContextItem: jest.fn(),
  OpenAssistantButton: () => <div>OpenAssistantButton</div>,
}));

jest.mock('react-use', () => ({
  ...jest.requireActual('react-use'),
  useMeasure: () => {
    const ref = useRef(null);
    return [ref, { width: 1600 }];
  },
}));

const truncated: SeedNode = {
  name: 'total',
  value: 100,
  self: 0,
  children: [
    {
      name: 'a',
      value: 60,
      self: 0,
      children: [
        { name: 'b', value: 40, self: 40 },
        { name: 'other', value: 20, self: 20 },
      ],
    },
    { name: 'c', value: 30, self: 30 },
    { name: 'other', value: 10, self: 10 },
  ],
};

const rootBatch = {
  left: {
    callees: fnode('', 100, 0, [
      fnode('a', 60, 0, [fnode('b', 40, 5, [], true), fnode('d', 20, 20)]),
      fnode('c', 30, 30),
      fnode('e', 10, 10),
    ]),
  },
};

const getTheme = () => createTheme({ colors: { mode: 'dark' } });

async function renderFlameGraph(seed: SeedNode, source: FakeSource, options: { diff?: boolean; only?: boolean } = {}) {
  const frame = seedFrame(seed, options.diff);
  await act(async () => {
    render(
      <FlameGraphContainer
        data={frame}
        getTheme={getTheme}
        projectionSource={source}
        showFlameGraphOnly={options.only}
      />
    );
  });
  await act(flush);
}

async function renderRefreshable(source: FakeSource, keepFocusOnDataChange = true) {
  const view = (projectionSource: FakeSource) => (
    <FlameGraphContainer
      data={seedFrame(truncated)}
      getTheme={getTheme}
      projectionSource={projectionSource}
      keepFocusOnDataChange={keepFocusOnDataChange}
    />
  );
  let rerender: (ui: ReactElement) => void;
  await act(async () => {
    rerender = render(view(source)).rerender;
  });
  await act(flush);
  return async (next: FakeSource) => {
    await act(async () => rerender(view(next)));
    await act(flush);
  };
}

const CANVAS_WIDTH = 1000;

async function focusBlock(user: ReturnType<typeof userEvent.setup>, at: number, level: number) {
  const click = new MouseEvent('click', { bubbles: true });
  Object.defineProperty(click, 'offsetX', { get: () => at * CANVAS_WIDTH });
  Object.defineProperty(click, 'offsetY', { get: () => level * PIXELS_PER_LEVEL + PIXELS_PER_LEVEL / 2 });
  fireEvent(screen.getByTestId('flameGraph'), click);
  await user.click(screen.getByText('Focus block'));
  await act(flush);
}

function focusedShare() {
  return screen.queryByText(/% of total$/)?.textContent?.trim();
}

async function reportDemand() {
  await act(async () => {
    await jest.advanceTimersByTimeAsync(UNRESOLVED_REPORT_DELAY);
    await flush();
  });
}

async function showCallTree(user: ReturnType<typeof userEvent.setup>) {
  const callTreeOptions = screen.getAllByLabelText('Call Tree');
  await user.click(callTreeOptions[callTreeOptions.length - 1]);
  await act(flush);
}

function callTreeRows() {
  return within(screen.getByTestId('callTree'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('button').pop()?.textContent);
}

async function clickRow(user: ReturnType<typeof userEvent.setup>, label: string) {
  await user.click(within(screen.getByTestId('callTree')).getByRole('button', { name: label }));
  await act(flush);
}

let hiddenTop = 0;

class VisibleAreaObserver {
  constructor(private callback: IntersectionObserverCallback) {}

  observe(target: Element) {
    const boundingClientRect = target.getBoundingClientRect();
    const top = boundingClientRect.top + hiddenTop;
    const intersectionRect = {
      ...boundingClientRect,
      top,
      y: top,
      height: Math.max(boundingClientRect.bottom - top, 0),
    };
    const entry = { target, boundingClientRect, intersectionRect, isIntersecting: intersectionRect.height > 0 };
    Promise.resolve().then(() =>
      this.callback([entry as unknown as IntersectionObserverEntry], this as unknown as IntersectionObserver)
    );
  }

  unobserve() {}

  disconnect() {}
}

describe('progressive loading in views', () => {
  let user: ReturnType<typeof userEvent.setup>;
  const originalIntersectionObserver = global.IntersectionObserver;

  beforeEach(() => {
    jest.useFakeTimers();
    user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
    mockBoundingClientRect({ width: 800, height: 600, right: 800, bottom: 600 });
    hiddenTop = 0;
    global.IntersectionObserver = VisibleAreaObserver as unknown as typeof IntersectionObserver;
    flushTimersWith(jest.advanceTimersByTimeAsync);
  });

  afterEach(() => {
    flushTimersWith(undefined);
    global.IntersectionObserver = originalIntersectionObserver;
  });

  it('makes no requests for complete profiles', async () => {
    const source = new FakeSource();
    const complete: SeedNode = { name: 'total', value: 10, self: 0, children: [{ name: 'a', value: 10, self: 10 }] };
    await renderFlameGraph(complete, source);

    await showCallTree(user);
    await clickRow(user, 'a');
    await user.click(screen.getAllByLabelText('Show in sandwich view')[0]);
    await act(flush);

    expect(source.requests).toEqual([]);
    expect(source.functionRequests).toBe(0);
  });

  it('reveals call tree children only after they are loaded', async () => {
    const source = new FakeSource();
    await renderFlameGraph(truncated, source);
    await showCallTree(user);

    expect(callTreeRows()).toEqual(['total']);
    expect(source.find([])?.request).toEqual({ selection: 'rootPath', path: [], direction: 'callees', depth: 4 });

    await act(() => source.respond([], rootBatch));
    expect(callTreeRows()).toEqual(['total', 'a', 'c', 'e']);

    await clickRow(user, 'a');
    expect(callTreeRows()).toEqual(['total', 'a', 'b', 'd', 'c', 'e']);
    expect(source.pending).toEqual([]);

    await clickRow(user, 'b');
    expect(source.find(['a', 'b'])).toBeDefined();
    expect(callTreeRows()).toEqual(['total', 'a', 'b', 'd', 'c', 'e']);

    await act(() => source.fail(['a', 'b']));
    expect(callTreeRows()).toEqual(['total', 'a', 'b', 'd', 'c', 'e']);

    await clickRow(user, 'b');
    await act(() => source.respond(['a', 'b'], { left: { callees: fnode('b', 40, 5, [fnode('f', 35, 35)]) } }));
    expect(callTreeRows()).toEqual(['total', 'a', 'b', 'f', 'd', 'c', 'e']);
  });

  it('keeps call tree expansions when more data arrives', async () => {
    const source = new FakeSource();
    await renderFlameGraph(truncated, source);
    await showCallTree(user);
    await act(() => source.respond([], rootBatch));
    await clickRow(user, 'a');

    await act(async () => {
      source.resolveFunctions({ left: { total: 100, functions: [{ name: 'a', self: 0, total: 60 }] } });
      await flush();
    });

    expect(callTreeRows()).toEqual(['total', 'a', 'b', 'd', 'c', 'e']);
  });

  it('shows exact top table rows once loaded, including functions missing from the profile', async () => {
    const source = new FakeSource();
    await renderFlameGraph(truncated, source);

    expect(source.functionRequests).toBe(1);
    const table = screen.getByTestId('topTable');
    expect(within(table).queryByText('hidden')).not.toBeInTheDocument();
    expect(within(table).getByText('b')).toBeInTheDocument();
    expect(within(table).queryByText('other')).not.toBeInTheDocument();
    expect(screen.getByTestId('topTableRefining')).toBeInTheDocument();

    await act(async () => {
      source.resolveFunctions({
        left: {
          total: 100,
          functions: [
            { name: 'b', self: 40, total: 40 },
            { name: 'hidden', self: 20, total: 20 },
          ],
        },
      });
      await flush();
    });

    expect(within(table).getByText('hidden')).toBeInTheDocument();
    expect(within(table).queryByText('other')).not.toBeInTheDocument();
    expect(screen.queryByTestId('topTableRefining')).not.toBeInTheDocument();
  });

  it('keeps the provisional top table when exact rows fail to load', async () => {
    const source = new FakeSource();
    await renderFlameGraph(truncated, source);
    expect(screen.getByTestId('topTableRefining')).toBeInTheDocument();

    await act(async () => {
      source.failFunctions();
      await flush();
    });

    expect(screen.queryByTestId('topTableRefining')).not.toBeInTheDocument();
    expect(within(screen.getByTestId('topTable')).getByText('other')).toBeInTheDocument();
  });

  it('loads callers and callees for the sandwich view by function name', async () => {
    const source = new FakeSource();
    source.functionsResult = { left: { total: 100, functions: [{ name: 'hidden', self: 20, total: 20 }] } };
    await renderFlameGraph(truncated, source);

    await user.click(within(screen.getByTestId('topTable')).getByLabelText('Show in sandwich view'));
    await act(flush);

    expect(source.find(['hidden'], 'both')?.request).toEqual({
      selection: 'functionChain',
      path: ['hidden'],
      direction: 'both',
      depth: 4,
    });
  });

  it('does not load the main tree for a sandwich view that is still loading', async () => {
    const source = new FakeSource();
    const wide: SeedNode = {
      name: 'total',
      value: 10000,
      self: 0,
      children: [
        {
          name: 'a',
          value: 10000,
          self: 9960,
          children: [{ name: 'b', value: 40, self: 5, children: [{ name: 'other', value: 35, self: 35 }] }],
        },
      ],
    };
    await renderFlameGraph(wide, source);
    const before = source.requests.length;

    const row = within(screen.getByTestId('topTable'))
      .getAllByRole('row')
      .find((r) => within(r).queryByText('b', { exact: true }))!;
    await user.click(within(row).getByLabelText('Show in sandwich view'));
    await act(flush);

    expect(source.requests.slice(before)).toEqual([
      { selection: 'functionChain', path: ['b'], direction: 'both', depth: 4 },
    ]);
  });

  it('loads unresolved regions the flame graph shows', async () => {
    const source = new FakeSource();
    await renderFlameGraph(truncated, source, { only: true });

    expect(source.requests).toEqual([{ selection: 'rootPath', path: [], direction: 'callees', depth: 4 }]);
  });

  it('loads unresolved regions once they are scrolled into view', async () => {
    const source = new FakeSource();
    hiddenTop = 100;
    await renderFlameGraph(truncated, source, { only: true });
    await reportDemand();
    expect(source.requests).toEqual([]);

    hiddenTop = 0;
    document.body.dispatchEvent(new Event('scroll'));
    await reportDemand();
    expect(source.requests).toEqual([{ selection: 'rootPath', path: [], direction: 'callees', depth: 4 }]);
  });

  it('does not load regions the flame graph no longer shows after more data arrives', async () => {
    const source = new FakeSource();
    const deep: SeedNode = {
      name: 'total',
      value: 10000,
      self: 0,
      children: [
        {
          name: 'a',
          value: 4000,
          self: 0,
          children: [
            {
              name: 'b',
              value: 4000,
              self: 0,
              children: [
                {
                  name: 'c',
                  value: 4000,
                  self: 0,
                  children: [
                    {
                      name: 'd',
                      value: 4000,
                      self: 0,
                      children: [
                        { name: 'e', value: 4000, self: 0, children: [{ name: 'f', value: 4000, self: 4000 }] },
                      ],
                    },
                  ],
                },
              ],
            },
          ],
        },
        { name: 'other', value: 6000, self: 6000 },
      ],
    };
    await renderFlameGraph(deep, source, { only: true });
    await reportDemand();
    expect(source.requests).toEqual([{ selection: 'rootPath', path: [], direction: 'callees', depth: 4 }]);

    await act(() =>
      source.respond([], {
        left: {
          callees: fnode('', 10000, 0, [
            fnode('a', 4000, 0, [fnode('b', 4000, 4000)]),
            fnode('t', 5, 0, [fnode('u', 5, 0, [fnode('v', 5, 0, [fnode('w', 5, 0, [], true)])])]),
            fnode('x', 5995, 5995),
          ]),
        },
      })
    );
    await reportDemand();

    expect(source.requests).toHaveLength(1);
  });

  it('ignores unresolved regions too narrow to show detail', async () => {
    const source = new FakeSource();
    const narrow: SeedNode = {
      name: 'total',
      value: 1000,
      self: 0,
      children: [
        { name: 'a', value: 995, self: 995 },
        { name: 'other', value: 5, self: 5 },
      ],
    };
    await renderFlameGraph(narrow, source, { only: true });
    await reportDemand();

    expect(source.requests).toEqual([]);
  });

  describe('when the profile is refreshed', () => {
    let clientWidth: jest.SpyInstance;

    beforeEach(() => {
      mockBoundingClientRect({ width: 1600, height: 600, right: 1600, bottom: 600 });
      clientWidth = jest.spyOn(HTMLCanvasElement.prototype, 'clientWidth', 'get').mockReturnValue(CANVAS_WIDTH);
    });

    afterEach(() => {
      clientWidth.mockRestore();
    });

    it('keeps the focus on the same node', async () => {
      const source = new FakeSource();
      const refresh = await renderRefreshable(source);
      await act(() => source.respond([], rootBatch));
      await focusBlock(user, 0.75, 1);
      expect(focusedShare()).toBe('30% of total');

      await refresh(new FakeSource());

      expect(focusedShare()).toBe('30% of total');
    });

    it('focuses the closest loaded node until the focused one is loaded again', async () => {
      const source = new FakeSource();
      const refresh = await renderRefreshable(source);
      await act(() => source.respond([], rootBatch));
      await focusBlock(user, 0.5, 2);
      expect(focusedShare()).toBe('20% of total');

      const next = new FakeSource();
      await refresh(next);
      expect(focusedShare()).toBe('60% of total');

      await act(() => next.respond([], rootBatch));
      expect(focusedShare()).toBe('20% of total');
    });

    it('drops the focus when keepFocusOnDataChange is off', async () => {
      const source = new FakeSource();
      const refresh = await renderRefreshable(source, false);
      await act(() => source.respond([], rootBatch));
      await focusBlock(user, 0.75, 1);
      expect(focusedShare()).toBe('30% of total');

      await refresh(new FakeSource());

      expect(focusedShare()).toBeUndefined();
    });
  });

  it('computes diff percentages from the totals of each side', async () => {
    const source = new FakeSource();
    const diffSeed: SeedNode = {
      name: 'total',
      value: 100,
      self: 0,
      valueRight: 50,
      selfRight: 0,
      children: [
        { name: 'a', value: 100, self: 100, valueRight: 40, selfRight: 40 },
        { name: 'other', value: 0, self: 0, valueRight: 10, selfRight: 10 },
      ],
    };
    await renderFlameGraph(diffSeed, source, { diff: true });

    await act(async () => {
      source.resolveFunctions({
        left: { total: 200, functions: [{ name: 'only-left', self: 50, total: 50 }] },
        right: { total: 100, functions: [{ name: 'only-right', self: 25, total: 25 }] },
      });
      await flush();
    });

    const rows = within(screen.getByTestId('topTable'))
      .getAllByRole('row')
      .map((row) => row.textContent);
    expect(rows).toEqual(
      expect.arrayContaining([
        expect.stringMatching(/only-left.*25(\.00)?%.*0(\.00)?%/),
        expect.stringMatching(/only-right.*0(\.00)?%.*25(\.00)?%/),
      ])
    );
  });
});
