import { act, render, screen } from '@testing-library/react';
import { TestProvider } from 'test/helpers/TestProvider';

import { dateTime, getDefaultTimeRange, type TimeRange } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { configureStore } from 'app/store/configureStore';

import { ExploreToolbar } from './ExploreToolbar';
import { initialExploreState } from './state/main';
import { makeExplorePaneState } from './state/utils';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: () => ({
    get: () => Promise.resolve({}),
    getList: () => [],
    getInstanceSettings: () => {},
  }),
  usePluginLinks: jest.fn(() => ({ links: [], isLoading: false })),
}));

jest.mock('app/core/services/context_srv', () => ({
  contextSrv: {
    ...jest.requireActual('app/core/services/context_srv').contextSrv,
    hasPermission: () => false,
    isSignedIn: true,
    getValidIntervals: (defaultIntervals: string[]) => defaultIntervals,
  },
}));

// Widths reflect realistic rendered sizes of ExploreToolbar controls so the layout measurement
// reacts to the actual DOM rendered at each compaction level.
function estimateChildWidth(el: Element): number {
  const text = el.textContent ?? '';

  if (el.querySelector(`[data-testid="${selectors.components.TimePicker.openButton}"]`)) {
    const openBtn = el.querySelector(`[data-testid="${selectors.components.TimePicker.openButton}"]`);
    const label = openBtn?.textContent?.trim() ?? '';
    if (!label) {
      return 116;
    }
    return label.includes(' to ') ? 420 : 230;
  }

  if (el.querySelector(`[data-testid="${selectors.components.RefreshPicker.runButtonV2}"]`)) {
    return text.includes('Run query') ? 137 : 67;
  }

  if (el.querySelector(`[data-testid="${selectors.pages.Explore.toolbar.share}"]`)) {
    return text.includes('Share') ? 112 : 68;
  }

  if (el.querySelector(`[data-testid="${selectors.pages.Explore.toolbar.split}"]`)) {
    return text.includes('Split') ? 70 : 32;
  }

  if (el.querySelector(`[data-testid="${selectors.pages.Explore.toolbar.closeSplit}"]`)) {
    return text.includes('Close') ? 102 : 64;
  }

  return 0;
}

function estimateLeftWidth(el: Element): number {
  let width = 0;
  const outlineBtn = el.querySelector(`[data-testid="${selectors.pages.Explore.toolbar.contentOutline}"]`);
  if (outlineBtn) {
    width += outlineBtn.textContent?.includes('Outline') ? 95 : 40;
  }
  const dsContainer = el.querySelector(`[data-testid="${selectors.components.DataSourcePicker.container}"]`);
  if (dsContainer) {
    width += getComputedStyle(dsContainer).width === '64px' ? 68 : 204;
  }
  return width;
}

describe('ExploreToolbar', () => {
  let currentToolbarWidth = 1200;
  let resizeObservers: Array<{ targets: Set<Element>; callback: ResizeObserverCallback }> = [];
  const originalResizeObserver = globalThis.ResizeObserver;
  const originalClientWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth');
  const originalOffsetWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth');
  const originalScrollWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollWidth');

  beforeEach(() => {
    currentToolbarWidth = 1200;
    resizeObservers = [];

    globalThis.ResizeObserver = class MockResizeObserver implements ResizeObserver {
      private entry: { targets: Set<Element>; callback: ResizeObserverCallback };
      constructor(callback: ResizeObserverCallback) {
        this.entry = { targets: new Set(), callback };
        resizeObservers.push(this.entry);
      }
      observe(target: Element) {
        this.entry.targets.add(target);
      }
      unobserve(target: Element) {
        this.entry.targets.delete(target);
      }
      disconnect() {
        this.entry.targets.clear();
      }
    };

    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get(this: HTMLElement) {
        if (this.getAttribute('data-testid') === selectors.pages.Explore.toolbar.bar) {
          return currentToolbarWidth;
        }
        return 0;
      },
    });

    Object.defineProperty(HTMLElement.prototype, 'scrollWidth', {
      configurable: true,
      get(this: HTMLElement) {
        if (this.parentElement?.getAttribute('data-testid') === selectors.pages.Explore.toolbar.bar) {
          if (this === this.parentElement.firstElementChild) {
            return estimateLeftWidth(this);
          }
        }
        return 0;
      },
    });

    Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
      configurable: true,
      get(this: HTMLElement) {
        if (this.parentElement?.getAttribute('data-testid') === selectors.pages.Explore.toolbar.bar) {
          if (this === this.parentElement.firstElementChild) {
            return estimateLeftWidth(this);
          }
        }
        const grandParent = this.parentElement?.parentElement;
        if (
          grandParent?.getAttribute('data-testid') === selectors.pages.Explore.toolbar.bar &&
          this.parentElement === grandParent.lastElementChild
        ) {
          return estimateChildWidth(this);
        }
        return 0;
      },
    });
  });

  afterEach(() => {
    globalThis.ResizeObserver = originalResizeObserver;
    if (originalClientWidth) {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', originalClientWidth);
    }
    if (originalOffsetWidth) {
      Object.defineProperty(HTMLElement.prototype, 'offsetWidth', originalOffsetWidth);
    }
    if (originalScrollWidth) {
      Object.defineProperty(HTMLElement.prototype, 'scrollWidth', originalScrollWidth);
    }
  });

  function triggerToolbarResize(width: number) {
    currentToolbarWidth = width;
    const nav = screen.getByTestId(selectors.pages.Explore.toolbar.bar);
    act(() => {
      for (const observer of resizeObservers) {
        if (observer.targets.has(nav)) {
          observer.callback([], {} as ResizeObserver);
        }
      }
    });
  }

  async function renderToolbar({
    containerWidth = 1000,
    splitted = false,
    range = getDefaultTimeRange(),
  }: {
    containerWidth?: number;
    splitted?: boolean;
    range?: TimeRange;
  } = {}) {
    const leftPane = {
      ...makeExplorePaneState(),
      containerWidth,
      range,
    };
    const panes = splitted
      ? {
          left: leftPane,
          right: { ...makeExplorePaneState(), containerWidth, range },
        }
      : { left: leftPane };

    const store = configureStore({
      explore: {
        ...initialExploreState,
        panes,
      },
    });

    const result = render(
      <TestProvider store={store}>
        <ExploreToolbar
          exploreId="left"
          onChangeTime={jest.fn()}
          onContentOutlineToogle={jest.fn()}
          isContentOutlineOpen={true}
        />
      </TestProvider>
    );

    await screen.findByTestId(selectors.components.DataSourcePicker.container);

    return result;
  }

  it('keeps the time picker expanded when the toolbar has space even if containerWidth is below 1210', async () => {
    // Full width needed: left (95 + 204 = 299) + right (70 + 230 + 137 + 112 = 549) = 848px
    currentToolbarWidth = 1050;
    await renderToolbar({ containerWidth: 900 });

    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.split)).toHaveTextContent('Split');
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.share)).toHaveTextContent('Share');
    expect(screen.getByTestId(selectors.components.RefreshPicker.runButtonV2)).toHaveTextContent('Run query');
  });

  it('keeps the time picker expanded in split view when the toolbar has space', async () => {
    // Split left pane has no Share button and icon-only Outline: left (40 + 204 = 244) + right (102 + 230 + 137 = 469) = 713px
    currentToolbarWidth = 900;
    await renderToolbar({ containerWidth: 700, splitted: true });

    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');
  });

  it('compacts secondary action buttons before collapsing the time picker', async () => {
    // Level 0 needs 848px; Level 1 needs left (40 + 204 = 244) + right (32 + 230 + 67 + 68 = 397) = 641px
    currentToolbarWidth = 750;
    await renderToolbar({ containerWidth: 600 });

    // Time picker and data source picker stay expanded
    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');
    expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
      'placeholder',
      'Select data source'
    );

    // Secondary action buttons become icon-only
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.contentOutline)).not.toHaveTextContent('Outline');
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.split)).not.toHaveTextContent('Split');
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.share)).not.toHaveTextContent('Share');
    expect(screen.getByTestId(selectors.components.RefreshPicker.runButtonV2)).not.toHaveTextContent('Run query');
  });

  it('collapses the time picker before the data source picker when space is still insufficient', async () => {
    // Level 1 needs 641px; Level 2 needs left (244) + right (32 + 116 + 67 + 68 = 283) = 527px
    currentToolbarWidth = 580;
    await renderToolbar({ containerWidth: 500 });

    expect(screen.getByTestId(selectors.components.TimePicker.openButton).textContent).toBe('');
    expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
      'placeholder',
      'Select data source'
    );
  });

  it('collapses the data source picker when even the compact time picker overflows', async () => {
    // Level 2 needs 527px; Level 3 needs left (40 + 68 = 108) + right (283) = 391px
    currentToolbarWidth = 450;
    await renderToolbar({ containerWidth: 400 });

    expect(screen.getByTestId(selectors.components.TimePicker.openButton).textContent).toBe('');
    expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute('placeholder', '');
  });

  it('progressively expands controls back when the toolbar widens', async () => {
    currentToolbarWidth = 450;
    await renderToolbar({ containerWidth: 400 });

    expect(screen.getByTestId(selectors.components.TimePicker.openButton).textContent).toBe('');
    expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute('placeholder', '');

    // Enough for Level 2 (527px) -> data source picker expands, time picker stays collapsed
    triggerToolbarResize(550);
    expect(screen.getByTestId(selectors.components.DataSourcePicker.inputV2)).toHaveAttribute(
      'placeholder',
      'Select data source'
    );
    expect(screen.getByTestId(selectors.components.TimePicker.openButton).textContent).toBe('');

    // Enough for Level 1 (641px) -> time picker expands, secondary actions stay compact
    triggerToolbarResize(700);
    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.split)).not.toHaveTextContent('Split');

    // Enough for Level 0 (848px) -> all labels expand
    triggerToolbarResize(900);
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.split)).toHaveTextContent('Split');
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.share)).toHaveTextContent('Share');
  });

  it('re-evaluates compaction when the time range changes between absolute and relative', async () => {
    const absoluteFrom = dateTime('2026-01-01T08:00:00Z');
    const absoluteTo = dateTime('2026-01-01T09:00:00Z');
    const absoluteRange: TimeRange = {
      from: absoluteFrom,
      to: absoluteTo,
      raw: { from: absoluteFrom, to: absoluteTo },
    };

    // With absolute range: Level 1 needs left (244) + right (32 + 420 + 67 + 68 = 587) = 831px
    // With relative range: Level 1 needs 641px
    currentToolbarWidth = 750;
    const { rerender } = await renderToolbar({ range: absoluteRange });

    expect(screen.getByTestId(selectors.components.TimePicker.openButton).textContent).toBe('');

    // Switch to a shorter relative range; time picker should expand automatically
    const relativeRange = getDefaultTimeRange();
    const updatedStore = configureStore({
      explore: {
        ...initialExploreState,
        panes: {
          left: {
            ...makeExplorePaneState(),
            containerWidth: 600,
            range: relativeRange,
          },
        },
      },
    });
    rerender(
      <TestProvider store={updatedStore}>
        <ExploreToolbar
          exploreId="left"
          onChangeTime={jest.fn()}
          onContentOutlineToogle={jest.fn()}
          isContentOutlineOpen={true}
        />
      </TestProvider>
    );
    await screen.findByTestId(selectors.components.DataSourcePicker.container);

    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');
  });

  it('compacts when toolbar content grows after mount via ResizeObserver', async () => {
    // Starts fitting at Level 0 (848px <= 900px)
    currentToolbarWidth = 900;
    await renderToolbar({ containerWidth: 700 });
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.split)).toHaveTextContent('Split');
    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');

    // Simulate a late-loading extension (e.g. "Go queryless" or lazy "Add to dashboard") widening leftWrapper by 120px
    const nav = screen.getByTestId(selectors.pages.Explore.toolbar.bar);
    const leftWrapper = nav.firstElementChild!;
    Object.defineProperty(leftWrapper, 'scrollWidth', {
      configurable: true,
      get: () => estimateLeftWidth(leftWrapper) + 120,
    });
    Object.defineProperty(leftWrapper, 'offsetWidth', {
      configurable: true,
      get: () => estimateLeftWidth(leftWrapper) + 120,
    });

    act(() => {
      for (const observer of resizeObservers) {
        if (observer.targets.has(leftWrapper)) {
          observer.callback([], {} as ResizeObserver);
        }
      }
    });

    // Level 0 now needs 968px > 900px; Level 1 needs 761px <= 900px, so actions compact while time picker stays expanded
    expect(screen.getByTestId(selectors.pages.Explore.toolbar.split)).not.toHaveTextContent('Split');
    expect(screen.getByTestId(selectors.components.TimePicker.openButton)).toHaveTextContent('Last 6 hours');
  });
});
