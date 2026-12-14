import { type performanceUtils } from '@grafana/scenes';

import { registerPerformanceObserver } from './performanceUtils';
import { sendRenderComplete } from './sendRenderComplete';

const TEXT_PANEL_RENDER_STATE = 'data-text-panel-render-state';
const unreadyTextFrame = `iframe[${TEXT_PANEL_RENDER_STATE}]:not([${TEXT_PANEL_RENDER_STATE}="ready"])`;

/**
 * Scene profiling tracks the host panel render, not asynchronous content inside Text v2 frames.
 */
export class ReportRenderReadinessObserver implements performanceUtils.ScenePerformanceObserver {
  private textFrameObserver?: MutationObserver;

  onDashboardInteractionComplete = (data: performanceUtils.DashboardInteractionCompleteData): void => {
    if (
      data.interactionType !== 'dashboard_view' ||
      typeof window.__grafanaImageRendererMessageChannel !== 'function'
    ) {
      return;
    }

    this.textFrameObserver?.disconnect();
    this.textFrameObserver = undefined;

    if (!document.querySelector(unreadyTextFrame)) {
      sendRenderComplete(true);
      return;
    }

    // Any completion message starts capture, even on failure. Let the renderer time out if a frame stays unready.
    this.textFrameObserver = new MutationObserver(() => {
      if (!document.querySelector(unreadyTextFrame)) {
        this.textFrameObserver?.disconnect();
        this.textFrameObserver = undefined;
        sendRenderComplete(true);
      }
    });
    this.textFrameObserver.observe(document.body, {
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
