import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import React from 'react';
import type uPlot from 'uplot';

import { createTheme } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { DashboardCursorSync, ScaleDirection, ScaleOrientation } from '@grafana/schema';

import { mockThemeContext } from '../../../themes/ThemeContext';
import { UPlotConfigBuilder } from '../config/UPlotConfigBuilder';

import { TooltipHoverMode, TooltipPlugin2, TOOLTIP_OFFSET } from './TooltipPlugin2';

type UPlotConfigHookName = 'init' | 'ready' | 'setCursor' | 'setLegend' | 'setSeries' | 'setSelect' | 'setSize';

describe('TooltipPlugin2', () => {
  let config: UPlotConfigBuilder;
  let addHookSpy: jest.SpyInstance;
  let restoreTheme: () => void;

  beforeEach(() => {
    config = new UPlotConfigBuilder();
    addHookSpy = jest.spyOn(config, 'addHook');
    restoreTheme = mockThemeContext(createTheme());
  });

  afterEach(() => {
    addHookSpy.mockRestore();
    restoreTheme();
  });

  const setUp = (
    uPlotOverrides?: Partial<uPlot>,
    tooltipOverrides?: Partial<React.ComponentProps<typeof TooltipPlugin2>>
  ) => {
    const view = render(
      <TooltipPlugin2
        config={config}
        hoverMode={TooltipHoverMode.xOne}
        render={() => <span>Tooltip content</span>}
        {...tooltipOverrides}
      />
    );

    const getHook = (hookName: UPlotConfigHookName) =>
      addHookSpy.mock.calls.filter((call) => call[0] === hookName).at(-1)?.[1];

    const initialize = getHook('init') as (u: uPlot) => void;
    const initCallback = (plot: uPlot) => act(() => initialize(plot));
    const setSeriesCallback = getHook('setSeries') as (u: uPlot, seriesIdx: number | null) => void;
    const readyCallback = getHook('ready') as () => void;
    const setLegendCallback = getHook('setLegend') as (u: uPlot) => void;
    const { mockUPlot, setCursor } = createMockUPlot(uPlotOverrides);

    return { view, mockUPlot, initCallback, setSeriesCallback, setCursor, readyCallback, setLegendCallback, getHook };
  };

  /** Fresh object each call — init may mutate `cursor.drag` (e.g. clientZoom shift+mousedown). */
  const createDefaultMockCursor = (): uPlot.Cursor => ({
    left: 50,
    top: 50,
    event: new MouseEvent('mousemove', { clientX: 100, clientY: 100 }),
    idxs: [null, 5],
    drag: { x: true, y: false, setScale: false },
  });

  const createMockUPlot = (overrides?: Partial<uPlot>) => {
    const root = document.createElement('div');
    const over = document.createElement('div');
    const setCursor = jest.fn();
    const setSelect = jest.fn();
    const setScale = jest.fn();
    const syncRect = jest.fn();

    const mockUPlot = {
      root,
      over,
      rect: { left: 0, top: 0, width: 800, height: 400, bottom: 400, right: 800 },
      cursor: createDefaultMockCursor(),
      scales: { x: { ori: 0 } },
      setCursor,
      setScale,
      setSelect,
      syncRect,
      select: { left: 0, top: 0, width: 0, height: 0 },
      ...overrides,
    } as uPlot;

    return { mockUPlot, setCursor };
  };

  const renderFirstDataLinkTitle: React.ComponentProps<typeof TooltipPlugin2>['render'] = (
    _u,
    _dataIdxs,
    _seriesIdx,
    _isPinned,
    _dismiss,
    _timeRange,
    _viaSync,
    dataLinks
  ) => <span>{dataLinks.length > 0 ? dataLinks[0].title : 'Tooltip content'}</span>;

  const getTooltipWrapper = () => screen.getByText('Tooltip content').closest<HTMLElement>('[aria-live="polite"]');

  const expectedTooltipTransform = (u: uPlot) => {
    const left = u.cursor.left ?? -10;
    const top = u.cursor.top ?? -10;
    const shiftX = u.rect.left + left + TOOLTIP_OFFSET;
    const shiftY = u.rect.top + top + TOOLTIP_OFFSET;
    return `translateX(${shiftX}px)  translateY(${shiftY}px) `;
  };

  /** DOM / React may normalize whitespace on `style.transform`. */
  const normalizeCssTransform = (value: string | undefined) => value?.replace(/\s+/g, ' ').trim() ?? '';

  const identityPosToVal = () => jest.fn((pos: number) => pos);

  const expectUPlotSelectCleared = (mockUPlot: uPlot) => {
    expect(mockUPlot.setSelect).toHaveBeenCalledWith({ left: 0, width: 0, top: 0, height: 0 }, false);
  };

  const getSetSelectHook = (getHook: (name: UPlotConfigHookName) => (u: uPlot) => void) => getHook('setSelect');

  describe('on hover', () => {
    it('renders', async () => {
      const { setSeriesCallback, initCallback, mockUPlot } = setUp();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      expect(screen.getByText('Tooltip content')).toBeInTheDocument();
    });

    it('touch screen dispatches mousemove event on hover', async () => {
      const { setSeriesCallback, initCallback, mockUPlot } = setUp({
        cursor: createDefaultMockCursor(),
      });
      const dispatchEventSpy = jest.spyOn(mockUPlot.over, 'dispatchEvent');

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      expect(screen.getByText('Tooltip content')).toBeInTheDocument();
      expect(dispatchEventSpy).toHaveBeenCalled();

      const dispatched = dispatchEventSpy.mock.calls.map((call) => call[0]).find((ev) => ev.type === 'mousemove');
      expect(dispatched).toBeInstanceOf(MouseEvent);
      expect(dispatched?.type).toBe('mousemove');

      dispatchEventSpy.mockRestore();
    });

    it('desktop device sets uPlot cursor on hover', async () => {
      config.addScale({
        scaleKey: 'x',
        orientation: ScaleOrientation.Horizontal,
        direction: ScaleDirection.Right,
        isTime: true,
      });

      const { setSeriesCallback, initCallback, mockUPlot, readyCallback, setLegendCallback, setCursor } = setUp(
        {
          cursor: {
            left: 44,
            top: 77,
            event: undefined,
            idxs: [null, 5],
            drag: { x: true, y: false, setScale: false },
          },
        },
        { syncMode: DashboardCursorSync.Tooltip }
      );

      await act(async () => {
        initCallback(mockUPlot);
        readyCallback();
        setLegendCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      expect(screen.getByText('Tooltip content')).toBeInTheDocument();
      expect(setCursor).toHaveBeenCalledWith({ left: 44, top: 77 }, true);
    });
  });

  it('applies the panel width limit to the shared tooltip surface', async () => {
    const { setSeriesCallback, initCallback, mockUPlot } = setUp(undefined, { maxWidth: 320 });
    await act(async () => {
      initCallback(mockUPlot);
      setSeriesCallback(mockUPlot, 1);
    });
    expect(screen.getByTestId(selectors.components.Panels.Visualization.Tooltip.Wrapper)).toHaveStyle({
      maxWidth: 'min(320px, calc(100vw - 32px))',
    });
  });

  it('does not constrain unpinned tooltip height', async () => {
    const { setSeriesCallback, initCallback, mockUPlot } = setUp(undefined, {
      render: () => <div style={{ minHeight: 1200 }}>Tooltip content</div>,
    });
    await act(async () => {
      initCallback(mockUPlot);
      setSeriesCallback(mockUPlot, 1);
    });

    const surface = screen.getByTestId(selectors.components.Panels.Visualization.Tooltip.Wrapper);
    expect(surface).not.toHaveStyle({ maxHeight: 'calc(100vh - 32px)' });
  });

  it('keeps the pinned close button outside scrolling content and dismisses on click', async () => {
    const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUp(undefined, {
      maxWidth: 320,
      render: () => <div style={{ minHeight: 1200, minWidth: 1200 }}>Tooltip content</div>,
    });
    await act(async () => {
      initCallback(mockUPlot);
      setSeriesCallback(mockUPlot, 1);
      setLegendCallback(mockUPlot);
      mockUPlot.over.dispatchEvent(new MouseEvent('click'));
    });
    const close = await screen.findByRole('button', { name: 'Close' });
    const surface = screen.getByTestId(selectors.components.Panels.Visualization.Tooltip.Wrapper);
    expect(surface).toHaveStyle({ overflowY: 'auto' });
    expect(surface).toContainElement(screen.getByText('Tooltip content'));
    expect(surface).not.toContainElement(close);
    expect(surface.parentElement).toContainElement(close);
    fireEvent.scroll(surface, { target: { scrollTop: 200 } });
    expect(close).toBeVisible();
    await userEvent.click(close);
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument());
  });

  it('tabs to the pinned close button before tooltip content', async () => {
    const user = userEvent.setup();
    const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUp(undefined, {
      render: () => <button type="button">Tooltip action</button>,
    });
    await act(async () => {
      initCallback(mockUPlot);
      setSeriesCallback(mockUPlot, 1);
      setLegendCallback(mockUPlot);
      mockUPlot.over.dispatchEvent(new MouseEvent('click'));
    });

    const close = await screen.findByRole('button', { name: 'Close' });
    await user.tab();
    expect(close).toHaveFocus();
    await user.tab();
    expect(screen.getByRole('button', { name: 'Tooltip action' })).toHaveFocus();
    await user.tab({ shift: true });
    expect(close).toHaveFocus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument());
  });

  describe('clientZoom', () => {
    it('zooms y-axis without issuing query', async () => {
      const posToVal = identityPosToVal();
      const queryZoom = jest.fn();

      const { initCallback, mockUPlot, getHook } = setUp(
        {
          cursor: createDefaultMockCursor(),
          select: { left: 0, top: 10, width: 0, height: 50 },
          posToVal,
          scales: { x: { ori: 0 }, y: {} },
        },
        { clientZoom: true, queryZoom }
      );

      const setSelectHook = getSetSelectHook(getHook);

      await act(async () => {
        initCallback(mockUPlot);
        // y-only zoom uses outer `yDrag` set by shift+mousedown (see TooltipPlugin2 init + setSelect).
        mockUPlot.over.dispatchEvent(
          new MouseEvent('mousedown', { button: 0, shiftKey: true, clientX: 100, clientY: 100 })
        );
        setSelectHook(mockUPlot);
      });

      expect(mockUPlot.setScale).toHaveBeenCalledWith('y', { min: 60, max: 10 });
      expect(queryZoom).not.toHaveBeenCalled();
      expectUPlotSelectCleared(mockUPlot);
    });
  });

  describe('dataLinks', () => {
    it('renders', async () => {
      const getDataLinks = jest.fn(() => [
        {
          href: 'https://example.com',
          title: 'Data link label',
          target: '_blank' as const,
          origin: {},
        },
      ]);

      const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUp(undefined, {
        getDataLinks,
        render: renderFirstDataLinkTitle,
      });

      await act(async () => {
        initCallback(mockUPlot);
        setLegendCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      await act(async () => {
        mockUPlot.over.dispatchEvent(new MouseEvent('click'));
      });

      await waitFor(() => {
        expect(screen.getByText('Data link label')).toBeInTheDocument();
      });
      expect(getDataLinks).toHaveBeenCalledWith(1, 5);
    });

    it('oneClick', async () => {
      const windowOpen = jest.spyOn(window, 'open').mockImplementation(() => null);

      const getDataLinks = jest.fn(() => [
        {
          href: 'https://example.com/oneclick',
          title: 'One-click link',
          target: '_blank' as const,
          origin: {},
          oneClick: true,
        },
      ]);

      const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUp(undefined, {
        getDataLinks,
        render: renderFirstDataLinkTitle,
      });

      await act(async () => {
        initCallback(mockUPlot);
        setLegendCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      await act(async () => {
        mockUPlot.over.dispatchEvent(new MouseEvent('click'));
      });

      expect(windowOpen).toHaveBeenCalledWith('https://example.com/oneclick', '_blank');
      expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
      expect(getDataLinks).toHaveBeenCalledWith(1, 5);

      windowOpen.mockRestore();
    });
  });

  describe('setCursor', () => {
    it('sets transform', async () => {
      const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback, getHook } = setUp();
      const setCursorHook = getHook('setCursor') as (u: uPlot) => void;

      await act(async () => {
        initCallback(mockUPlot);
        setLegendCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      act(() => {
        setCursorHook(mockUPlot);
      });

      expect(normalizeCssTransform(getTooltipWrapper()?.style.transform)).toBe(
        normalizeCssTransform(expectedTooltipTransform(mockUPlot))
      );
    });

    it('schedules render', async () => {
      const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback, getHook } = setUp();
      const setCursorHook = getHook('setCursor') as (u: uPlot) => void;

      await act(async () => {
        initCallback(mockUPlot);
        setLegendCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        // Before the hover microtask runs and the portaled tooltip mounts, `domRef` is still null;
        // setCursor then updates `_style` and calls `scheduleRender()` (TooltipPlugin2 setCursor hook).
        setCursorHook(mockUPlot);
      });

      expect(normalizeCssTransform(getTooltipWrapper()?.style.transform)).toBe(
        normalizeCssTransform(expectedTooltipTransform(mockUPlot))
      );
    });

    describe('when the tooltip fits on neither side of the cursor', () => {
      const windowSize = { innerWidth: window.innerWidth, innerHeight: window.innerHeight };

      const resizeWindow = (innerWidth: number, innerHeight: number) => {
        Object.defineProperty(window, 'innerWidth', { value: innerWidth, configurable: true });
        Object.defineProperty(window, 'innerHeight', { value: innerHeight, configurable: true });
      };

      afterEach(() => {
        resizeWindow(windowSize.innerWidth, windowSize.innerHeight);
        jest.restoreAllMocks();
      });

      it.each([
        {
          axis: 'horizontally',
          window: [400, 768],
          cursor: { left: 200, top: 50 },
          // the 300px tooltip and its offset fit neither right (200 + 310 > 384) nor left (200 - 310 < 0) of the cursor,
          // and there is more room on the left, so it opens there and slides right to the window's edge
          expected: 'translateX(0px) translateY(60px)',
        },
        {
          axis: 'vertically',
          window: [1024, 400],
          cursor: { left: 50, top: 190 },
          // the 200px tooltip and its offset fit neither below (190 + 210 > 384) nor above (190 - 210 < 0) the cursor,
          // and there is more room below, so it opens there and slides up until its bottom is inside the window
          expected: 'translateX(60px) translateY(184px)',
        },
      ])('keeps it inside the window $axis', async ({ window: [innerWidth, innerHeight], cursor, expected }) => {
        resizeWindow(innerWidth, innerHeight);
        // the global ResizeObserver mock reports a 500px box on a timer, which would race the measured size below
        jest.spyOn(ResizeObserver.prototype, 'observe').mockImplementation(() => {});
        jest
          .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
          .mockReturnValue({ width: 300, height: 200 } as DOMRect);

        const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback, getHook } = setUp();
        const setCursorHook = getHook('setCursor') as (u: uPlot) => void;
        Object.assign(mockUPlot.cursor, cursor);

        await act(async () => {
          initCallback(mockUPlot);
          setLegendCallback(mockUPlot);
          setSeriesCallback(mockUPlot, 1);
        });

        act(() => {
          setCursorHook(mockUPlot);
        });

        expect(normalizeCssTransform(getTooltipWrapper()?.style.transform)).toBe(expected);
      });

      it('places it again once it grows too tall for the side it opened on', async () => {
        resizeWindow(1024, 400);
        let notifyResize: (height: number) => void = () => {};
        jest.spyOn(window, 'ResizeObserver').mockImplementation((callback) => {
          const observer = { observe: () => {}, unobserve: () => {}, disconnect: () => {} };
          notifyResize = (height) =>
            callback(
              [{ borderBoxSize: [{ inlineSize: 300, blockSize: height }] } as unknown as ResizeObserverEntry],
              observer
            );
          return observer;
        });
        jest
          .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
          .mockReturnValue({ width: 300, height: 200 } as DOMRect);

        const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback, getHook } = setUp();
        const setCursorHook = getHook('setCursor') as (u: uPlot) => void;
        Object.assign(mockUPlot.cursor, { left: 50, top: 150 });

        await act(async () => {
          initCallback(mockUPlot);
          setLegendCallback(mockUPlot);
          setSeriesCallback(mockUPlot, 1);
        });

        act(() => {
          setCursorHook(mockUPlot);
        });

        // 150 + 210 fits in the 384px of usable height below the cursor
        expect(normalizeCssTransform(getTooltipWrapper()?.style.transform)).toBe('translateX(60px) translateY(160px)');

        act(() => notifyResize(300));

        // 150 + 310 fits neither below nor above, so it slides up until its bottom is inside the window
        expect(normalizeCssTransform(getTooltipWrapper()?.style.transform)).toBe('translateX(60px) translateY(84px)');
      });
    });
  });

  describe('resizing', () => {
    it.each([
      {
        trigger: 'the plot',
        resize: (getHook: (name: UPlotConfigHookName) => unknown, u: uPlot) =>
          (getHook('setSize') as (u: uPlot) => void)(u),
      },
      { trigger: 'the window', resize: () => window.dispatchEvent(new Event('resize')) },
    ])('moves a pinned tooltip with its point when $trigger resizes', async ({ resize }) => {
      const { setSeriesCallback, initCallback, mockUPlot, setLegendCallback, getHook } = setUp();
      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
        mockUPlot.over.dispatchEvent(new MouseEvent('click'));
      });
      await screen.findByRole('button', { name: 'Close' });

      Object.assign(mockUPlot.rect, { left: 100, top: 50 });
      mockUPlot.cursor.left = 300;
      mockUPlot.cursor.top = 180;
      act(() => resize(getHook, mockUPlot));

      expect(normalizeCssTransform(getTooltipWrapper()?.style.transform)).toBe('translateX(410px) translateY(240px)');
    });
  });

  describe('setSelect', () => {
    it('xDrag', async () => {
      const onSelectRange = jest.fn();
      const queryZoom = jest.fn();
      const posToVal = identityPosToVal();

      const { initCallback, mockUPlot, getHook } = setUp(
        {
          cursor: createDefaultMockCursor(),
          select: { left: 10, width: 50, top: 0, height: 0 },
          posToVal,
        },
        { queryZoom, onSelectRange }
      );

      const setSelectHook = getSetSelectHook(getHook);

      await act(async () => {
        initCallback(mockUPlot);
        setSelectHook(mockUPlot);
      });

      expect(onSelectRange).toHaveBeenCalledWith([{ x: { from: 10, to: 60 } }]);
      expect(queryZoom).not.toHaveBeenCalled();
      expectUPlotSelectCleared(mockUPlot);
    });

    it('yDrag', async () => {
      config.addScale({
        scaleKey: 'y',
        orientation: ScaleOrientation.Vertical,
        direction: ScaleDirection.Up,
        isTime: false,
      });

      const onSelectRange = jest.fn();
      const queryZoom = jest.fn();
      const posToVal = identityPosToVal();

      const { initCallback, mockUPlot, getHook } = setUp(
        {
          cursor: { ...createDefaultMockCursor(), drag: { x: false, y: true, setScale: false } },
          select: { left: 0, top: 10, width: 0, height: 50 },
          posToVal,
        },
        { queryZoom, onSelectRange }
      );

      const setSelectHook = getSetSelectHook(getHook);

      await act(async () => {
        initCallback(mockUPlot);
        setSelectHook(mockUPlot);
      });

      expect(onSelectRange).toHaveBeenCalledWith([{ y: { from: 60, to: 10 } }]);
      expect(queryZoom).not.toHaveBeenCalled();
      expectUPlotSelectCleared(mockUPlot);
    });
  });

  describe('housekeeping', () => {
    it('should disconnect observables on unmount', () => {
      const disconnectSpy = jest.spyOn(ResizeObserver.prototype, 'disconnect');

      const { view } = setUp();

      expect(disconnectSpy).not.toHaveBeenCalled();

      view.unmount();

      expect(disconnectSpy).toHaveBeenCalled();

      disconnectSpy.mockRestore();
    });

    it('removes window resize listener on unmount', () => {
      const addSpy = jest.spyOn(window, 'addEventListener');
      const { view } = setUp();

      const resizeRegistration = addSpy.mock.calls.find((call) => call[0] === 'resize');
      expect(resizeRegistration).toBeDefined();
      const updateWinSize = resizeRegistration![1];

      addSpy.mockRestore();

      const removeSpy = jest.spyOn(window, 'removeEventListener');
      view.unmount();

      expect(removeSpy).toHaveBeenCalledWith('resize', updateWinSize);
      removeSpy.mockRestore();
    });

    it('should disconnect sizeRef observable on config change', async () => {
      const disconnectSpy = jest.spyOn(ResizeObserver.prototype, 'disconnect');
      const { view } = setUp();
      expect(disconnectSpy).not.toHaveBeenCalled();

      view.rerender(
        <TooltipPlugin2
          config={new UPlotConfigBuilder()}
          hoverMode={TooltipHoverMode.xOne}
          render={() => <span>Tooltip content</span>}
        />
      );

      expect(disconnectSpy).toHaveBeenCalled();
      disconnectSpy.mockRestore();

      view.unmount();
    });

    it('removes document outside-click listeners on unmount after tooltip is pinned', async () => {
      const removeSpy = jest.spyOn(document, 'removeEventListener');
      const { view, mockUPlot, initCallback, setSeriesCallback, setLegendCallback } = setUp();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
        mockUPlot.over.dispatchEvent(new MouseEvent('click'));
      });

      await waitFor(() => {
        expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument();
      });

      removeSpy.mockClear();
      view.unmount();

      expect(removeSpy).toHaveBeenCalledWith('mousedown', expect.any(Function), true);
      expect(removeSpy).toHaveBeenCalledWith('keydown', expect.any(Function), true);

      removeSpy.mockRestore();
    });

    it('refreshes the cached plot rect before uPlot handles a mousedown', () => {
      const { view, initCallback, mockUPlot } = setUp();
      const uPlotMousedown = jest.fn(() => expect(mockUPlot.syncRect).toHaveBeenCalledWith(true));

      mockUPlot.root.appendChild(mockUPlot.over);
      // uPlot registers its own mousedown handler on u.over before init fires; the capture listener on the root
      // must still refresh the rect before that handler reads it
      mockUPlot.over.addEventListener('mousedown', uPlotMousedown);
      initCallback(mockUPlot);

      mockUPlot.over.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));

      expect(uPlotMousedown).toHaveBeenCalled();
      expect(mockUPlot.syncRect).toHaveBeenCalledTimes(1);

      view.unmount();
    });

    it('registers u.over event listeners on init', () => {
      const { view, initCallback, mockUPlot } = setUp();
      const addSpy = jest.spyOn(mockUPlot.over, 'addEventListener');

      initCallback(mockUPlot);

      expect(addSpy).toHaveBeenCalledWith('click', expect.any(Function), {
        signal: expect.any(AbortSignal),
      });

      addSpy.mockRestore();
      view.unmount();
    });

    const hookTypes = [
      'init',
      'setSelect',
      'setData',
      'setSeries',
      'setLegend',
      'ready',
      'setCursor',
      'setSize',
    ] as const;

    it('registers each hook once under StrictMode effect replay', () => {
      const view = render(
        <React.StrictMode>
          <TooltipPlugin2
            config={config}
            hoverMode={TooltipHoverMode.xOne}
            render={() => <span>Tooltip content</span>}
          />
        </React.StrictMode>
      );

      const hooks = config.getConfig().hooks!;
      for (const type of hookTypes) {
        expect(hooks[type]).toHaveLength(1);
      }

      view.unmount();

      for (const type of hookTypes) {
        expect(hooks[type]).toHaveLength(0);
      }
    });

    it('resets a y zoom on double click after a StrictMode replay', async () => {
      const setCursorSpy = jest.spyOn(config, 'setCursor');
      render(
        <React.StrictMode>
          <TooltipPlugin2
            config={config}
            hoverMode={TooltipHoverMode.xOne}
            render={() => <span>Tooltip content</span>}
            clientZoom
          />
        </React.StrictMode>
      );

      // the cursor binding is stateless, so the one Plot cached from the first run doesn't hold stale zoom state
      const firstCursor = setCursorSpy.mock.calls[0][0]!;
      expect(firstCursor.bind!.dblclick!({} as uPlot, document.createElement('div'), () => null)).toBeNull();

      const hooks = config.getConfig().hooks!;
      const { mockUPlot } = createMockUPlot({
        cursor: { ...createDefaultMockCursor(), event: new MouseEvent('mousedown') },
        select: { left: 0, top: 10, width: 0, height: 50 },
        posToVal: identityPosToVal(),
        scales: { x: { ori: 0 }, y: {} },
      });

      await act(async () => {
        (hooks.init![0] as (u: uPlot) => void)(mockUPlot);
        mockUPlot.over.dispatchEvent(
          new MouseEvent('mousedown', { button: 0, shiftKey: true, clientX: 100, clientY: 100 })
        );
        (hooks.setSelect![0] as (u: uPlot) => void)(mockUPlot);
      });
      expect(mockUPlot.setScale).toHaveBeenCalledWith('y', { min: 60, max: 10 });

      mockUPlot.over.dispatchEvent(new MouseEvent('dblclick'));

      expect(mockUPlot.setScale).toHaveBeenCalledWith('y', { min: null, max: null });
      setCursorSpy.mockRestore();
    });

    it('does not run its hooks on a plot that outlives the tooltip', () => {
      const queryZoom = jest.fn();
      const view = render(
        <TooltipPlugin2
          config={config}
          hoverMode={TooltipHoverMode.xOne}
          render={() => <span>Tooltip content</span>}
          queryZoom={queryZoom}
        />
      );

      // uPlot copies the hook arrays when it's built, so a plot that already exists keeps these after cleanup
      const setSelect = config.getConfig().hooks!.setSelect![0] as (u: uPlot) => void;
      const { mockUPlot } = createMockUPlot({
        cursor: { ...createDefaultMockCursor(), event: new MouseEvent('mouseup') },
        select: { left: 10, top: 0, width: 50, height: 0 },
        posToVal: identityPosToVal(),
        scales: { x: { ori: 0 }, y: {} },
      });

      view.unmount();
      setSelect(mockUPlot);

      expect(queryZoom).not.toHaveBeenCalled();
      expect(mockUPlot.setSelect).not.toHaveBeenCalled();
    });

    it('removes the plot listeners added in init on unmount', () => {
      const { view, initCallback, mockUPlot } = setUp(undefined, { clientZoom: true });
      mockUPlot.root.appendChild(mockUPlot.over);
      initCallback(mockUPlot);

      view.unmount();

      mockUPlot.over.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, shiftKey: true }));
      expect(mockUPlot.syncRect).not.toHaveBeenCalled();
      expect(mockUPlot.cursor.drag!.y).toBe(false);
    });

    it('does not pin from a click handled before unmount', async () => {
      jest.useFakeTimers();
      try {
        const { view, mockUPlot, initCallback, setSeriesCallback, setLegendCallback } = setUp();

        await act(async () => {
          initCallback(mockUPlot);
          setSeriesCallback(mockUPlot, 1);
          setLegendCallback(mockUPlot);
          mockUPlot.over.dispatchEvent(new MouseEvent('click'));
        });

        const addSpy = jest.spyOn(document, 'addEventListener');
        view.unmount();
        act(() => jest.runAllTimers());

        // the pin was scheduled with setTimeout; after cleanup it must not lock the cursor or add document listeners
        expect(addSpy).not.toHaveBeenCalledWith('mousedown', expect.any(Function), true);
        // @ts-ignore
        expect(mockUPlot.cursor._lock).toBeUndefined();
        addSpy.mockRestore();
      } finally {
        jest.useRealTimers();
      }
    });

    it('should dismiss tooltip on window scroll', async () => {
      const scrollContainer = document.createElement('div');
      const { view, setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUp();

      scrollContainer.appendChild(mockUPlot.root);
      document.body.appendChild(scrollContainer);

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
      });

      expect(screen.getByText('Tooltip content')).toBeInTheDocument();
      jest.mocked(mockUPlot.setCursor).mockClear();

      await act(async () => {
        scrollContainer.dispatchEvent(new Event('scroll'));
      });

      expect(mockUPlot.setCursor).toHaveBeenCalledWith({ left: -10, top: -10 });

      document.body.removeChild(scrollContainer);
      view.unmount();
    });

    it('ends a drag on mouseup and stops listening for it', () => {
      const { view, initCallback, mockUPlot } = setUp(undefined, { clientZoom: true });

      initCallback(mockUPlot);

      mockUPlot.over.dispatchEvent(new MouseEvent('mousedown', { shiftKey: true }));
      expect(mockUPlot.over).toHaveClass('zoom-drag');
      expect(mockUPlot.cursor.drag!.y).toBe(true);

      document.dispatchEvent(new MouseEvent('mouseup'));
      expect(mockUPlot.over).not.toHaveClass('zoom-drag');
      expect(mockUPlot.cursor.drag!.x).toBe(true);
      expect(mockUPlot.cursor.drag!.y).toBe(false);

      // the mouseup listeners ran once and were removed
      mockUPlot.over.classList.add('zoom-drag');
      document.dispatchEvent(new MouseEvent('mouseup'));
      expect(mockUPlot.over).toHaveClass('zoom-drag');

      view.unmount();
    });

    it('ends a drag still in progress when it unmounts', () => {
      const { view, initCallback, mockUPlot } = setUp(undefined, { clientZoom: true });

      initCallback(mockUPlot);

      mockUPlot.over.dispatchEvent(new MouseEvent('mousedown', { shiftKey: true }));
      expect(mockUPlot.over).toHaveClass('zoom-drag');
      expect(mockUPlot.cursor.drag!.y).toBe(true);

      view.unmount();

      // the plot outlives the tooltip, so it must not stay in y-drag mode with the drag class
      expect(mockUPlot.over).not.toHaveClass('zoom-drag');
      expect(mockUPlot.cursor.drag!.x).toBe(true);
      expect(mockUPlot.cursor.drag!.y).toBe(false);

      // and the selection the drag leaves is hidden once it ends
      jest.mocked(mockUPlot.setSelect).mockClear();
      document.dispatchEvent(new MouseEvent('mouseup'));
      expect(mockUPlot.setSelect).toHaveBeenCalledWith({ left: 0, width: 0, top: 0, height: 0 }, false);

      // only for that drag
      jest.mocked(mockUPlot.setSelect).mockClear();
      document.dispatchEvent(new MouseEvent('mouseup'));
      expect(mockUPlot.setSelect).not.toHaveBeenCalled();
    });

    it('unlocks the cursor when it unmounts with the tooltip pinned', async () => {
      const { view, mockUPlot, initCallback, setSeriesCallback, setLegendCallback } = setUp();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
        mockUPlot.over.dispatchEvent(new MouseEvent('click'));
      });

      await waitFor(() => {
        expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument();
      });
      // @ts-ignore
      expect(mockUPlot.cursor._lock).toBe(true);

      view.unmount();

      // @ts-ignore
      expect(mockUPlot.cursor._lock).toBe(false);
    });
  });

  // A Document Picture-in-Picture window (the Grafana Assistant pop-out) is another realm, as an iframe is: the chart's
  // nodes and the events dispatched there belong to that window, not this one.
  describe('when the chart is in another window', () => {
    let iframe: HTMLIFrameElement;
    let otherWindow: Window & typeof globalThis;

    beforeEach(() => {
      iframe = document.createElement('iframe');
      document.body.append(iframe);
      // typed as a realm's global object, so its constructors (MouseEvent, KeyboardEvent) are on it
      const contentWindow = iframe.contentDocument?.defaultView;
      if (contentWindow == null) {
        throw new Error('jsdom gave the iframe no window');
      }
      otherWindow = contentWindow;
    });

    afterEach(() => {
      iframe.remove();
    });

    const setUpInOtherWindow = (tooltipOverrides?: Partial<React.ComponentProps<typeof TooltipPlugin2>>) => {
      const root = otherWindow.document.createElement('div');
      const over = otherWindow.document.createElement('div');
      root.append(over);
      otherWindow.document.body.append(root);
      return setUp({ root, over }, tooltipOverrides);
    };

    const pinTooltip = async (mockUPlot: uPlot) => {
      await act(async () => {
        mockUPlot.over.dispatchEvent(new otherWindow.MouseEvent('click'));
      });
      await waitFor(() => {
        expect(within(otherWindow.document.body).getByRole('button', { name: 'Close' })).toBeInTheDocument();
      });
    };

    it('renders the tooltip in the window the chart is in', async () => {
      const { view, setSeriesCallback, initCallback, mockUPlot } = setUpInOtherWindow();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      expect(within(otherWindow.document.body).getByText('Tooltip content')).toBeInTheDocument();
      expect(screen.queryByText('Tooltip content')).not.toBeInTheDocument();

      view.unmount();
    });

    it('flips the tooltip at the edge of the window the chart is in', async () => {
      Object.defineProperty(otherWindow, 'innerWidth', { value: 300, configurable: true });
      // the global ResizeObserver mock reports a 500px box on a timer, which would race the zero-size layout below
      const observeSpy = jest.spyOn(ResizeObserver.prototype, 'observe').mockImplementation(() => {});
      const { view, setSeriesCallback, initCallback, mockUPlot, setLegendCallback, getHook } = setUpInOtherWindow();
      const setCursorHook = getHook('setCursor') as (u: uPlot) => void;
      mockUPlot.cursor.left = 280;

      await act(async () => {
        initCallback(mockUPlot);
        setLegendCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      act(() => {
        setCursorHook(mockUPlot);
      });

      const wrapper = within(otherWindow.document.body)
        .getByText('Tooltip content')
        .closest<HTMLElement>('[aria-live="polite"]');
      // 280px + the 10px offset passes the 300px window less its 16px scrollbar allowance, so it opens to the left.
      expect(normalizeCssTransform(wrapper?.style.transform)).toBe(
        'translateX(270px) translateX(-100%) translateY(60px)'
      );

      observeSpy.mockRestore();
      view.unmount();
    });

    it("re-sends the last mouse move once the tooltip has a size, timing it by that window's clock", async () => {
      const { view, setSeriesCallback, initCallback, mockUPlot } = setUpInOtherWindow();
      const move = new otherWindow.MouseEvent('mousemove', { clientX: 100, clientY: 100 });
      // that window's clock starts when it opens, later than this one's
      Object.defineProperty(move, 'timeStamp', { value: performance.now() - 1000 });
      const nowSpy = jest.spyOn(otherWindow.performance, 'now').mockReturnValue(move.timeStamp + 5);
      mockUPlot.cursor.event = move;
      const dispatchSpy = jest.spyOn(mockUPlot.over, 'dispatchEvent');

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
      });

      expect(dispatchSpy).toHaveBeenCalledWith(move);

      nowSpy.mockRestore();
      view.unmount();
    });

    it('dismisses a pinned tooltip when Escape is pressed in that window', async () => {
      const { view, setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUpInOtherWindow();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
      });
      await pinTooltip(mockUPlot);

      await act(async () => {
        otherWindow.document.dispatchEvent(new otherWindow.KeyboardEvent('keydown', { key: 'Escape' }));
      });

      // dismissing unrenders after a short delay
      await waitFor(() => {
        expect(within(otherWindow.document.body).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
      });
      expect(mockUPlot.setCursor).toHaveBeenCalledWith({ left: -10, top: -10 });

      view.unmount();
    });

    it('keeps a pinned tooltip open on a press inside it and dismisses it on a press outside', async () => {
      const { view, setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUpInOtherWindow();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
      });
      await pinTooltip(mockUPlot);
      const closeButton = within(otherWindow.document.body).getByRole('button', { name: 'Close' });
      jest.mocked(mockUPlot.setCursor).mockClear();

      await act(async () => {
        closeButton.dispatchEvent(new otherWindow.MouseEvent('mousedown', { bubbles: true }));
      });
      // dismissing resets the cursor at once
      expect(mockUPlot.setCursor).not.toHaveBeenCalledWith({ left: -10, top: -10 });

      await act(async () => {
        otherWindow.document.body.dispatchEvent(new otherWindow.MouseEvent('mousedown', { bubbles: true }));
      });
      await waitFor(() => {
        expect(within(otherWindow.document.body).queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
      });

      view.unmount();
    });

    it.each(['scroll', 'resize'])("refreshes uPlot's cached plot position on a %s of that window", (type) => {
      const { view, initCallback, mockUPlot } = setUpInOtherWindow();

      initCallback(mockUPlot);
      jest.mocked(mockUPlot.syncRect).mockClear();
      // uPlot only listens for these in the main window, where it was loaded.
      otherWindow.dispatchEvent(new otherWindow.Event(type));

      expect(mockUPlot.syncRect).toHaveBeenCalledWith(true);

      view.unmount();
    });

    it('dismisses a hovering tooltip when something the chart is in scrolls in that window', async () => {
      const { view, setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUpInOtherWindow();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
      });
      jest.mocked(mockUPlot.setCursor).mockClear();

      await act(async () => {
        otherWindow.document.body.dispatchEvent(new otherWindow.Event('scroll'));
      });

      expect(mockUPlot.setCursor).toHaveBeenCalledWith({ left: -10, top: -10 });

      view.unmount();
    });

    it('stops listening for scrolls and resizes of this window once the plot is in another one', () => {
      const { view, initCallback, mockUPlot } = setUpInOtherWindow();

      initCallback(mockUPlot);
      jest.mocked(mockUPlot.syncRect).mockClear();
      window.dispatchEvent(new Event('resize'));
      window.dispatchEvent(new Event('scroll'));

      expect(mockUPlot.syncRect).not.toHaveBeenCalled();

      view.unmount();
    });

    it('stops listening for Escape in that window when it unmounts with the tooltip pinned', async () => {
      const { view, setSeriesCallback, initCallback, mockUPlot, setLegendCallback } = setUpInOtherWindow();

      await act(async () => {
        initCallback(mockUPlot);
        setSeriesCallback(mockUPlot, 1);
        setLegendCallback(mockUPlot);
      });
      await pinTooltip(mockUPlot);
      view.unmount();
      jest.mocked(mockUPlot.setCursor).mockClear();

      otherWindow.document.dispatchEvent(new otherWindow.KeyboardEvent('keydown', { key: 'Escape' }));

      expect(mockUPlot.setCursor).not.toHaveBeenCalled();
    });

    it('ends the zoom drag on a mouse release in that window', () => {
      const { view, initCallback, mockUPlot } = setUpInOtherWindow({ queryZoom: jest.fn() });

      initCallback(mockUPlot);
      mockUPlot.over.dispatchEvent(new otherWindow.MouseEvent('mousedown', { button: 0 }));
      expect(mockUPlot.over).toHaveClass('zoom-drag');

      otherWindow.document.dispatchEvent(new otherWindow.MouseEvent('mouseup'));

      expect(mockUPlot.over).not.toHaveClass('zoom-drag');

      view.unmount();
    });
  });
});
