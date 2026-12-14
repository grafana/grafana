import { type performanceUtils } from '@grafana/scenes';

import { registerPerformanceObserver } from './performanceUtils';
import { sendRenderComplete } from './sendRenderComplete';

const TEXT_PANEL_RENDER_STATE = 'data-text-panel-render-state';
const loadingTextFrame = `iframe[${TEXT_PANEL_RENDER_STATE}="loading"]`;

// Like notebook exports, print a partial report before the renderer's default readiness timeout.
const TEXT_FRAME_FALLBACK_MS = 20_000;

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
    const print = () => {
      observer.disconnect();
      clearTimeout(fallbackTimer);
      this.waitingForTextFrames = false;
      sendRenderComplete(true);
    };
    const observer = new MutationObserver(() => {
      if (!document.querySelector(loadingTextFrame)) {
        print();
      }
    });
    const fallbackTimer = setTimeout(print, TEXT_FRAME_FALLBACK_MS);
    observer.observe(document.body, {
      attributeFilter: [TEXT_PANEL_RENDER_STATE],
      childList: true,
      subtree: true,
    });
  };
}

let instance: ReportRenderReadinessObserver | null = null;

export function initializeReportRenderReadinessObserver(): void {
  if (!instance) {
    instance = new ReportRenderReadinessObserver();
    registerPerformanceObserver(instance, 'RRO');
  }
}
