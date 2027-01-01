import { act, render, screen, waitFor, waitForElementToBeRemoved } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { Subscription } from 'rxjs';
import type uPlot from 'uplot';

import {
  createTheme,
  DataHoverClearEvent,
  DataHoverEvent,
  type EventBus,
  EventBusSrv,
  LegacyGraphHoverEvent,
} from '@grafana/data';
import { DashboardCursorSync, ScaleDirection, ScaleOrientation } from '@grafana/schema';

import { UPlotChart } from '../Plot';
import { UPlotConfigBuilder } from '../config/UPlotConfigBuilder';

import { EventBusPlugin } from './EventBusPlugin';
import { TooltipHoverMode, TooltipPlugin2 } from './TooltipPlugin2';

import SpyInstance = jest.SpyInstance;

describe('EventBusPlugin', () => {
  let config: UPlotConfigBuilder;
  let eventBus: EventBusSrv;
  let addHookSpy: SpyInstance;
  let getStreamSpy: SpyInstance;

  beforeEach(() => {
    config = new UPlotConfigBuilder();
    eventBus = new EventBusSrv();
    addHookSpy = jest.spyOn(config, 'addHook');
    getStreamSpy = jest.spyOn(eventBus, 'getStream');
  });

  afterEach(() => {
    getStreamSpy.mockRestore();
    addHookSpy.mockRestore();
  });

  it('registers uPlot hooks', () => {
    render(<EventBusPlugin config={config} eventBus={eventBus} />);

    expect(addHookSpy).toHaveBeenCalledWith('init', expect.any(Function));
    expect(addHookSpy).toHaveBeenCalledWith('setSeries', expect.any(Function));
    expect(addHookSpy).toHaveBeenCalledWith('setLegend', expect.any(Function));
  });

  it('subscribes to eventBus events', () => {
    render(<EventBusPlugin config={config} eventBus={eventBus} />);

    expect(getStreamSpy).toHaveBeenCalledWith(DataHoverEvent);
    expect(getStreamSpy).toHaveBeenCalledWith(LegacyGraphHoverEvent);
    expect(getStreamSpy).toHaveBeenCalledWith(DataHoverClearEvent);
  });

  it('unsubscribes on unmount', () => {
    // Prototype spy: restored before this test ends so other suites are unaffected.
    const unsubscribeSpy = jest.spyOn(Subscription.prototype, 'unsubscribe');

    const { unmount } = render(<EventBusPlugin config={config} eventBus={eventBus} />);

    expect(unsubscribeSpy).not.toHaveBeenCalled();
    expect(() => unmount()).not.toThrow();
    expect(unsubscribeSpy).toHaveBeenCalled();
    unsubscribeSpy.mockRestore();
  });

  it('registers hooks again when config instance changes', () => {
    const first = new UPlotConfigBuilder();
    const second = new UPlotConfigBuilder();
    const bus = new EventBusSrv();
    const spyFirst = jest.spyOn(first, 'addHook');
    const spySecond = jest.spyOn(second, 'addHook');

    const { rerender } = render(<EventBusPlugin config={first} eventBus={bus} />);

    expect(spyFirst).toHaveBeenCalledWith('init', expect.any(Function));

    rerender(<EventBusPlugin config={second} eventBus={bus} />);

    expect(spySecond).toHaveBeenCalledWith('init', expect.any(Function));

    spyFirst.mockRestore();
    spySecond.mockRestore();
  });

  describe('handleCursorUpdate', () => {
    const height = 400;
    const time = 42;
    const left = 123;
    const valToPos = jest.fn(() => left);
    const setCursor = jest.fn();
    const initUPlot = (uPlotOverrides?: Partial<uPlot>) => {
      const mockU = {
        valToPos,
        setCursor,
        rect: { height },
        cursor: { _lock: false },
        ...uPlotOverrides,
      } as unknown as uPlot;
      const initCallback = addHookSpy.mock.calls.filter((call) => call[0] === 'init').at(-1)?.[1] as (u: uPlot) => void;
      expect(initCallback).toBeDefined();
      initCallback(mockU);
    };

    beforeEach(() => {
      setCursor.mockClear();
      valToPos.mockClear();
    });

    it('DataHoverEvent external hover', () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initUPlot();
      eventBus.publish(
        new DataHoverEvent({
          point: { time },
        })
      );

      expect(valToPos).toHaveBeenCalledWith(time, 'x');
      expect(setCursor).toHaveBeenCalledWith({ left, top: height / 2 });
    });

    it('ignores uPlot DataHoverEvent external hover', () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initUPlot();
      eventBus.publish(
        new DataHoverEvent({
          point: { time },
        }).setTags(['uplot'])
      );

      expect(valToPos).not.toHaveBeenCalled();
      expect(setCursor).not.toHaveBeenCalled();
    });

    it('ignores uPlot DataHoverClearEvent', () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initUPlot();
      eventBus.publish(new DataHoverClearEvent().setTags(['uplot']));
      expect(setCursor).not.toHaveBeenCalled();
    });

    it('LegacyGraphHoverEvent external hover', () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initUPlot();
      eventBus.publish(
        new LegacyGraphHoverEvent({
          point: { time },
          pos: { offset: { left: 0 } },
          panel: { id: 1 },
        })
      );

      expect(valToPos).toHaveBeenCalledWith(time, 'x');
      expect(setCursor).toHaveBeenCalledWith({ left, top: height / 2 });
    });
    it('DataHoverClearEvent: unlocked', () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initUPlot({ cursor: { _lock: false, event: new MouseEvent('mousemove'), left } } as unknown as uPlot);
      eventBus.publish(new DataHoverClearEvent());
      expect(setCursor).toHaveBeenCalledWith({ left: -10, top: -10 });
    });
    it('DataHoverClearEvent: locked', () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initUPlot({ cursor: { _lock: true, event: new MouseEvent('click'), left } } as unknown as uPlot);
      eventBus.publish(new DataHoverClearEvent());
      expect(setCursor).not.toHaveBeenCalled();
    });
  });

  describe('legend config', () => {
    let config: UPlotConfigBuilder;
    let eventBus: EventBusSrv;
    let publishSpy: jest.SpyInstance;
    let addHookSpy: jest.SpyInstance;
    let initCallback: (u: uPlot) => void, setLegendCallback: () => void, clearPublishes: () => void;

    const mockU = {
      cursor: {
        event: {},
        idxs: [2],
        top: 100,
      },
      data: [[10, 20, 30, 40, 50]],
      rect: { height: 400 },
    } as unknown as uPlot;

    const emitLegendEvents = () => {
      setLegendCallback();
      setLegendCallback();
      setLegendCallback();
    };

    const renderHelper = () => {
      render(<EventBusPlugin config={config} eventBus={eventBus} />);
      initCallback = addHookSpy.mock.calls.filter((call) => call[0] === 'init').at(-1)?.[1] as (u: uPlot) => void;
      setLegendCallback = addHookSpy.mock.calls.filter((call) => call[0] === 'setLegend').at(-1)?.[1] as () => void;
      clearPublishes = () =>
        publishSpy.mock.calls.filter((call) => call[0] instanceof DataHoverClearEvent && call[0].tags?.has('uplot'));
    };

    beforeEach(() => {
      jest.useFakeTimers();
      config = new UPlotConfigBuilder();
      eventBus = new EventBusSrv();
      publishSpy = jest.spyOn(eventBus, 'publish');
      addHookSpy = jest.spyOn(config, 'addHook');
    });

    afterEach(() => {
      publishSpy.mockRestore();
      addHookSpy.mockRestore();
      jest.useRealTimers();
    });

    it('throttles hoverEvent', () => {
      renderHelper();
      initCallback(mockU);
      emitLegendEvents();
      const hoverPublishes = () => publishSpy.mock.calls;
      expect(hoverPublishes()).toHaveLength(1);
      jest.advanceTimersByTime(100);
      expect(hoverPublishes()).toHaveLength(2);
    });
    it('throttles clearEvent', () => {
      renderHelper();
      const mockU = {
        cursor: {
          event: {},
          idxs: [null, null],
          top: 100,
        },
        data: [[10, 20, 30]],
        rect: { height: 400 },
      } as unknown as uPlot;

      initCallback(mockU);
      emitLegendEvents();

      expect(clearPublishes()).toHaveLength(1);
      jest.advanceTimersByTime(100);
      expect(clearPublishes()).toHaveLength(2);
    });
  });

  describe('on a real plot', () => {
    const data: uPlot.AlignedData = [
      [1000, 2000, 3000],
      [10, 20, 5],
    ];

    let dashboard: EventBusSrv;
    let logsPanel: EventBus;
    let user: UserEvent;

    beforeEach(() => {
      jest.useFakeTimers({ doNotFake: ['queueMicrotask'] });
      user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
      dashboard = new EventBusSrv();
      logsPanel = dashboard.newScopedBus('logs');
    });

    afterEach(() => {
      jest.useRealTimers();
    });

    const createPlot = async (syncMode?: DashboardCursorSync, hoverMode = TooltipHoverMode.xAll) => {
      const config = new UPlotConfigBuilder();
      config.addScale({
        scaleKey: 'x',
        isTime: true,
        orientation: ScaleOrientation.Horizontal,
        direction: ScaleDirection.Right,
      });
      config.addScale({ scaleKey: 'y', orientation: ScaleOrientation.Vertical, direction: ScaleDirection.Up });
      config.addSeries({ scaleKey: 'y', theme: createTheme() });

      const eventBus = dashboard.newScopedBus('timeseries');
      let plot: uPlot | undefined;

      render(
        <UPlotChart data={data} config={config} width={300} height={150} plotRef={(u) => (plot = u)}>
          <EventBusPlugin config={config} eventBus={eventBus} />
          {syncMode !== undefined && (
            <TooltipPlugin2
              config={config}
              hoverMode={hoverMode}
              syncMode={syncMode}
              render={(_u, dataIdxs, _seriesIdx, _isPinned, _dismiss, _timeRange, viaSync) => (
                <span>{`${viaSync ? 'Synced tooltip' : 'Tooltip'} at ${dataIdxs[0]}`}</span>
              )}
            />
          )}
        </UPlotChart>
      );

      await waitFor(() => expect(plot?.status).toBe(1));

      return plot!;
    };

    const hoverAndLeave = async (plot: uPlot) => {
      await user.pointer({ target: plot.over, coords: { clientX: 20, clientY: 50 } });
      await user.unhover(plot.over);
      await act(() => jest.advanceTimersByTimeAsync(200));
    };

    const hoverAndLeaveWithTooltip = async (plot: uPlot) => {
      await user.pointer({ target: plot.over, coords: { clientX: 20, clientY: 50 } });
      expect(await screen.findByText('Tooltip at 0')).toBeInTheDocument();
      await user.unhover(plot.over);
      await waitForElementToBeRemoved(() => screen.queryByText('Tooltip at 0'));
    };

    it('publishes nothing of its own when another panel hides or moves its cursor after a real hover', async () => {
      const plot = await createPlot();
      await hoverAndLeave(plot);
      const publishSpy = jest.spyOn(dashboard, 'publish');

      logsPanel.publish(new DataHoverClearEvent());
      logsPanel.publish(new DataHoverEvent({ point: { time: 3000 } }));
      act(() => jest.advanceTimersByTime(200));

      expect(plot.cursor.idx).toBe(2);
      expect(publishSpy).toHaveBeenCalledTimes(2);
    });

    it('hides its cursor on each clear when another panel hovers and clears in quick succession', async () => {
      const plot = await createPlot();
      const tablePanel = dashboard.newScopedBus('table');

      tablePanel.publish(new DataHoverEvent({ point: { time: 1000 } }));
      tablePanel.publish(new DataHoverClearEvent());
      tablePanel.publish(new DataHoverEvent({ point: { time: 2000 } }));
      expect(plot.cursor.idx).toBe(1);

      tablePanel.publish(new DataHoverClearEvent());

      expect(plot.cursor.left).toBe(-10);
    });

    it('does not open its tooltip under Shared crosshair when another panel moves its cursor after a real hover', async () => {
      const plot = await createPlot(DashboardCursorSync.Crosshair);
      await hoverAndLeaveWithTooltip(plot);

      logsPanel.publish(new DataHoverEvent({ point: { time: 3000 } }));
      expect(plot.cursor.idx).toBe(2);
      await act(() => jest.advanceTimersByTimeAsync(200));

      expect(screen.queryByText(/tooltip at/i)).not.toBeInTheDocument();
      expect(plot.cursor.idx).toBe(2);
    });

    it('shows a synced tooltip at the time of another panel under Shared tooltip after a real hover', async () => {
      const plot = await createPlot(DashboardCursorSync.Tooltip);
      await hoverAndLeaveWithTooltip(plot);

      logsPanel.publish(new DataHoverEvent({ point: { time: 3000 } }));

      expect(await screen.findByText('Synced tooltip at 2')).toBeInTheDocument();
      expect(plot.cursor.idx).toBe(2);
    });

    it('keeps a pinned cursor in place and follows another panel right after the tooltip is dismissed', async () => {
      const plot = await createPlot(DashboardCursorSync.Crosshair, TooltipHoverMode.xOne);
      const coords = { clientX: plot.valToPos(2000, 'x'), clientY: plot.valToPos(20, 'y') };
      await user.pointer([
        { target: plot.over, coords },
        { keys: '[MouseLeft]', target: plot.over, coords },
      ]);
      expect(await screen.findByRole('button', { name: 'Close' })).toBeInTheDocument();

      logsPanel.publish(new DataHoverEvent({ point: { time: 3000 } }));
      expect(plot.cursor.idx).toBe(1);

      await user.keyboard('{Escape}');
      logsPanel.publish(new DataHoverEvent({ point: { time: 3000 } }));
      expect(plot.cursor.idx).toBe(2);
      logsPanel.publish(new DataHoverClearEvent());
      expect(plot.cursor.left).toBe(-10);
      logsPanel.publish(new DataHoverEvent({ point: { time: 1000 } }));
      expect(plot.cursor.idx).toBe(0);

      await waitForElementToBeRemoved(() => screen.queryByRole('button', { name: 'Close' }));
      expect(plot.cursor.idx).toBe(0);
    });
  });
});
