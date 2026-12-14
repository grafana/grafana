import { performanceUtils } from '@grafana/scenes';

import {
  ReportRenderReadinessObserver,
  initializeReportRenderReadinessObserver,
} from './ReportRenderReadinessObserver';

describe('ReportRenderReadinessObserver', () => {
  let observer: ReportRenderReadinessObserver;
  let messageChannelMock: jest.Mock;

  beforeEach(() => {
    observer = new ReportRenderReadinessObserver();
    messageChannelMock = jest.fn();
    window.__grafanaImageRendererMessageChannel = messageChannelMock;
  });

  afterEach(() => {
    delete (window as Record<string, unknown>).__grafanaImageRendererMessageChannel;
  });

  describe('onDashboardInteractionComplete', () => {
    it('should send REPORT_RENDER_COMPLETE message for dashboard_view interactions', () => {
      observer.onDashboardInteractionComplete!({
        interactionType: 'dashboard_view',
        duration: 1234,
      } as performanceUtils.DashboardInteractionCompleteData);

      expect(messageChannelMock).toHaveBeenCalledWith(
        JSON.stringify({ type: 'REPORT_RENDER_COMPLETE', data: { success: true } })
      );
    });

    it('should not send a message for non-dashboard_view interactions', () => {
      observer.onDashboardInteractionComplete!({
        interactionType: 'refresh',
        duration: 500,
      } as performanceUtils.DashboardInteractionCompleteData);

      expect(messageChannelMock).not.toHaveBeenCalled();
    });

    it('should not send a message when __grafanaImageRendererMessageChannel is not defined', () => {
      delete (window as Record<string, unknown>).__grafanaImageRendererMessageChannel;

      observer.onDashboardInteractionComplete!({
        interactionType: 'dashboard_view',
        duration: 1234,
      } as performanceUtils.DashboardInteractionCompleteData);

      expect(messageChannelMock).not.toHaveBeenCalled();
    });

    it('should send a message for each dashboard_view completion', () => {
      observer.onDashboardInteractionComplete!({
        interactionType: 'dashboard_view',
        duration: 1000,
      } as performanceUtils.DashboardInteractionCompleteData);
      expect(messageChannelMock).toHaveBeenCalledTimes(1);

      observer.onDashboardInteractionComplete!({
        interactionType: 'dashboard_view',
        duration: 2000,
      } as performanceUtils.DashboardInteractionCompleteData);
      expect(messageChannelMock).toHaveBeenCalledTimes(2);
      expect(messageChannelMock).toHaveBeenLastCalledWith(
        JSON.stringify({ type: 'REPORT_RENDER_COMPLETE', data: { success: true } })
      );
    });
  });

  describe('renderer readiness deadline', () => {
    const dashboardView = {
      interactionType: 'dashboard_view',
      operationId: 'view',
      timestamp: 0,
      longFramesCount: 0,
      longFramesTotalTime: 0,
    };
    let frame: HTMLIFrameElement;

    beforeEach(() => {
      jest.useFakeTimers();
      frame = document.createElement('iframe');
      frame.dataset.textPanelRenderState = 'loading';
      document.body.append(frame);
    });

    afterEach(() => {
      frame.remove();
      delete window.__grafanaImageRendererReadinessDeadline;
      jest.useRealTimers();
    });

    it('leaves a second for the renderer when profiling finishes late', () => {
      window.__grafanaImageRendererReadinessDeadline = Date.now() + 30_000;
      jest.advanceTimersByTime(14_000);
      observer.onDashboardInteractionComplete(dashboardView);

      jest.advanceTimersByTime(14_999);
      expect(messageChannelMock).not.toHaveBeenCalled();
      jest.advanceTimersByTime(1);
      expect(messageChannelMock).toHaveBeenCalledTimes(1);
    });

    it('signals immediately when the remaining budget is already too short', () => {
      window.__grafanaImageRendererReadinessDeadline = Date.now() + 500;
      observer.onDashboardInteractionComplete(dashboardView);

      expect(messageChannelMock).toHaveBeenCalledTimes(1);
    });

    it('ignores a deadline announced after the last frame finished', async () => {
      observer.onDashboardInteractionComplete(dashboardView);
      frame.dataset.textPanelRenderState = 'ready';
      await Promise.resolve();
      expect(messageChannelMock).toHaveBeenCalledTimes(1);

      window.__grafanaImageRendererReadinessDeadline = Date.now() + 500;
      window.dispatchEvent(new Event('grafana-image-renderer-readiness-deadline'));
      jest.advanceTimersByTime(20_000);
      expect(messageChannelMock).toHaveBeenCalledTimes(1);
    });

    it.each([
      { remaining: 5_000, wait: 4_000 },
      { remaining: 30_000, wait: 18_000 },
    ])('waits another $wait ms when the renderer announces $remaining ms left during a wait', ({ remaining, wait }) => {
      observer.onDashboardInteractionComplete(dashboardView);
      jest.advanceTimersByTime(2_000);
      window.__grafanaImageRendererReadinessDeadline = Date.now() + remaining;
      window.dispatchEvent(new Event('grafana-image-renderer-readiness-deadline'));

      jest.advanceTimersByTime(wait - 1);
      expect(messageChannelMock).not.toHaveBeenCalled();
      jest.advanceTimersByTime(1);
      expect(messageChannelMock).toHaveBeenCalledTimes(1);
      jest.advanceTimersByTime(20_000);
      expect(messageChannelMock).toHaveBeenCalledTimes(1);
    });
  });

  describe('initializeReportRenderReadinessObserver', () => {
    let addObserverSpy: jest.SpyInstance;

    beforeEach(() => {
      const tracker = performanceUtils.getScenePerformanceTracker();
      addObserverSpy = jest.spyOn(tracker, 'addObserver');
    });

    afterEach(() => {
      addObserverSpy.mockRestore();
    });

    it('should register the observer with the performance tracker', () => {
      initializeReportRenderReadinessObserver();

      expect(addObserverSpy).toHaveBeenCalledWith(expect.any(ReportRenderReadinessObserver));
    });
  });
});
