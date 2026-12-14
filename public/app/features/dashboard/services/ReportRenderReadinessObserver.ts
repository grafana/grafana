import { type performanceUtils } from '@grafana/scenes';

import { registerPerformanceObserver } from './performanceUtils';
import { sendRenderComplete } from './sendRenderComplete';

const TEXT_PANEL_RENDER_STATE = 'data-text-panel-render-state';
const loadingTextFrame = `iframe[${TEXT_PANEL_RENDER_STATE}="loading"]`;

const TEXT_FRAME_FALLBACK_MS = 20_000;
const READINESS_DEADLINE_EVENT = 'grafana-image-renderer-readiness-deadline';
// Leave time for the browser to run the timer and deliver the binding message.
const RENDERER_MARGIN_MS = 1_000;

/**
 * Signals the image renderer through its chromedp binding when a render target is ready to capture.
 * The dashboard_view profile covers queries and host panel rendering, but not asynchronous content
 * inside Text v2 frames.
 */
export class ReportRenderReadinessObserver implements performanceUtils.ScenePerformanceObserver {
  private waitingForTextFrames = false;

  onDashboardInteractionComplete = (data: performanceUtils.DashboardInteractionCompleteData): void => {
    if (
      data.interactionType !== 'dashboard_view' ||
      typeof window.__grafanaImageRendererMessageChannel !== 'function' ||
      this.waitingForTextFrames
    ) {
      return;
    }

    if (!document.querySelector(loadingTextFrame)) {
      sendRenderComplete(true);
      return;
    }

    this.waitingForTextFrames = true;
    const fallbackAt = Date.now() + TEXT_FRAME_FALLBACK_MS;
    let fallbackTimer: ReturnType<typeof setTimeout>;

    const print = () => {
      observer.disconnect();
      window.removeEventListener(READINESS_DEADLINE_EVENT, scheduleFallback);
      clearTimeout(fallbackTimer);
      this.waitingForTextFrames = false;
      sendRenderComplete(true);
    };
    const scheduleFallback = () => {
      const deadline = window.__grafanaImageRendererReadinessDeadline;
      const printAt =
        deadline !== undefined && Number.isFinite(deadline)
          ? Math.min(fallbackAt, deadline - RENDERER_MARGIN_MS)
          : fallbackAt;
      const remaining = printAt - Date.now();
      clearTimeout(fallbackTimer);
      if (remaining <= 0) {
        print();
      } else {
        fallbackTimer = setTimeout(print, remaining);
      }
    };
    const observer = new MutationObserver(() => {
      if (!document.querySelector(loadingTextFrame)) {
        print();
      }
    });
    observer.observe(document.body, {
      attributeFilter: [TEXT_PANEL_RENDER_STATE],
      childList: true,
      subtree: true,
    });
    // The renderer starts its readiness clock after scrolling, which can finish after dashboard_view.
    window.addEventListener(READINESS_DEADLINE_EVENT, scheduleFallback);
    scheduleFallback();
  };
}

let instance: ReportRenderReadinessObserver | null = null;

export function initializeReportRenderReadinessObserver(): void {
  if (!instance) {
    instance = new ReportRenderReadinessObserver();
    registerPerformanceObserver(instance, 'RRO');
  }
}
