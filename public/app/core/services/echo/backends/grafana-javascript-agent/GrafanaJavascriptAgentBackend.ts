import { escapeRegex } from '@grafana/data';
import { type BaseTransport, defaultInternalLoggerLevel, type Faro } from '@grafana/faro-core';
import { ReplayInstrumentation } from '@grafana/faro-instrumentation-replay';
import {
  initializeFaro,
  type BrowserConfig,
  FetchTransport,
  getWebInstrumentations,
  type Instrumentation,
} from '@grafana/faro-web-sdk';
import { TracingInstrumentation } from '@grafana/faro-web-tracing';
import { type EchoBackend, type EchoEvent, EchoEventType } from '@grafana/runtime';
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
import { isMtFallbackConfigured } from 'app/core/navigation/mtFallback';
import { isRenderTarget } from 'app/features/dashboard/services/isRenderTarget';

import { EchoSrvTransport } from './EchoSrvTransport';
import { beforeSendHandler } from './beforeSendHandler';
import { setupFaroPageMeta } from './faroPageMeta';
import { type GrafanaJavascriptAgentBackendOptions, type GrafanaJavascriptAgentEchoEvent } from './types';

function isCrossOriginIframe() {
  try {
    return document.location.hostname !== window.parent.location.hostname;
  } catch (e) {
    return true;
  }
}

export const TRACKING_URLS = [
  /\.(google-analytics|googletagmanager)\.com/,
  /frontend-metrics/,
  /\/collect(?:\/[\w]*)?$/,
];

export class GrafanaJavascriptAgentBackend implements EchoBackend<
  GrafanaJavascriptAgentEchoEvent,
  GrafanaJavascriptAgentBackendOptions
> {
  supportedEvents = [EchoEventType.GrafanaJavascriptAgent];

  constructor(public options: GrafanaJavascriptAgentBackendOptions) {
    // configure instrumentations.
    const instrumentations: Instrumentation[] = [
      ...getWebInstrumentations({
        captureConsole: options.consoleInstrumentalizationEnabled,
        enablePerformanceInstrumentation: options.performanceInstrumentalizationEnabled,
        enableContentSecurityPolicyInstrumentation: options.cspInstrumentalizationEnabled,
      }),
    ];

    if (options.tracingInstrumentalizationEnabled) {
      instrumentations.push(new TracingInstrumentation({ mode: 'routing', fallback: true }));
    }

    const ignoreUrls = [...TRACKING_URLS, ...options.ignoreUrls];
    if (options.customEndpoint) {
      ignoreUrls.unshift(new RegExp(`.*${escapeRegex(options.customEndpoint)}.*`));
    }

    // Image renderer captures have no viewer to replay, and recording every mutation on large dashboards
    // delays them long enough for content to be captured before it renders.
    const sessionReplayEnabled =
      getFeatureFlagClient().getBooleanValue(FlagKeys.FaroSessionReplay, false) && !isRenderTarget();

    const transports: BaseTransport[] = [new EchoSrvTransport({ ignoreUrls })];

    // If in cross origin iframe, default to writing to instance logging endpoint
    if (options.customEndpoint && !isCrossOriginIframe()) {
      transports.push(
        new FetchTransport({
          url: options.customEndpoint,
          apiKey: options.apiKey,
          // When session replay is enabled, gzip-compress request bodies via the browser's
          // CompressionStream — session replay produces the large payloads that benefit most.
          // Falls back to uncompressed when CompressionStream is unavailable.
          ...(sessionReplayEnabled ? { requestCompression: true } : {}),
        })
      );
    }

    // Assigned after init; onSessionChange can fire during initializeFaro, before page meta exists.
    let refreshFaroPageMeta: (() => void) | undefined;

    // initialize GrafanaJavascriptAgent so it can set up its hooks and start collecting errors
    const grafanaJavaScriptAgentOptions: BrowserConfig = {
      app: {
        name: 'grafana-frontend',
        version: options.buildInfo.version,
        environment: options.buildInfo.env,
      },

      user: {
        id: options.userIdentifier,
      },

      instrumentations: instrumentations,
      transports,

      consoleInstrumentation: {
        serializeErrors: true,
      },
      ignoreErrors: [
        'ResizeObserver loop limit exceeded',
        'ResizeObserver loop completed',
        'Non-Error exception captured with keys',
        'Failed sending payload to the receiver',
      ],
      ignoreUrls,
      trackResources: options.trackResources,
      sessionTracking: {
        persistent: true,
        // Lets frontend monitoring split signals by whether the stack has the MT fallback enabled.
        // Faro copies these config attributes into every new session, so they survive rotation.
        session: {
          attributes: {
            mtFallbackConfigured: String(isMtFallbackConfigured()),
          },
        },
        // Faro rotates sessions on expiration/inactivity without navigation; re-anchor the
        // sessionStart page attribute so it never describes the previous session.
        onSessionChange: () => refreshFaroPageMeta?.(),
      },
      batching: {
        sendTimeout: 2000,
        itemLimit: 250,
      },
      beforeSend: (item) => beforeSendHandler(options.botFilterEnabled, item),
      internalLoggerLevel: options.internalLoggerLevel ?? defaultInternalLoggerLevel,
    };

    const faro = initializeFaro(grafanaJavaScriptAgentOptions);

    if (faro) {
      // Attach navigation + session context (referrer, previousUrl, sessionStart) to the meta of
      // every emitted signal.
      refreshFaroPageMeta = setupFaroPageMeta(faro);

      if (sessionReplayEnabled) {
        this.initReplayAfterDomRendered(faro);
      }
    }
  }

  /**
   * Defer rrweb session replay until React has committed its initial render.
   *
   * rrweb's record() takes a full DOM snapshot on start and then tracks
   * incremental mutations. If it starts before React renders, the snapshot
   * captures an empty #reactRoot and the entire first render arrives as one
   * massive mutation batch — which triggers a known rrweb bug where the
   * MutationBuffer.emit() addList silently drops nodes it cannot resolve.
   * Those dropped nodes later surface as "[replayer] Node with id 'X' not found."
   *
   * By observing #reactRoot for its first child, we start rrweb only after
   * React has committed, so the snapshot contains the real UI and the
   * problematic initial mutation batch never occurs.
   */
  private initReplayAfterDomRendered(faro: Faro): void {
    const addReplay = () => {
      faro.instrumentations.add(
        new ReplayInstrumentation({
          maskAllInputs: true,
          maskTextSelector: '*',
          collectFonts: false,
          inlineImages: false,
          inlineStylesheet: false,
          recordCrossOriginIframes: false,
        })
      );
    };

    const reactRoot = document.getElementById('reactRoot');
    if (reactRoot && reactRoot.childNodes.length > 0) {
      requestAnimationFrame(addReplay);
      return;
    }

    const observer = new MutationObserver((_mutations, obs) => {
      obs.disconnect();
      requestAnimationFrame(addReplay);
    });

    observer.observe(reactRoot ?? document.body, { childList: true });
  }

  // noop because the EchoSrvTransport registered in Faro will already broadcast all signals emitted by the Faro API
  addEvent = (e: EchoEvent) => {};

  // backend will log events to stdout, and at least in case of hosted grafana they will be
  // ingested into Loki. Due to Loki limitations logs cannot be backdated,
  // so not using buffering for this backend to make sure that events are logged as close
  // to their context as possible
  flush = () => {};
}
