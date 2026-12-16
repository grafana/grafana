import { type BuildInfo } from '@grafana/data';
import { GrafanaEdition } from '@grafana/data/internal';
import { type Faro, type Instrumentation } from '@grafana/faro-core';
import { ReplayInstrumentation } from '@grafana/faro-instrumentation-replay';
import * as faroWebSdkModule from '@grafana/faro-web-sdk';
import {
  type BrowserConfig,
  FetchTransport,
  SessionInstrumentation,
  UserActionInstrumentation,
  ErrorsInstrumentation,
  WebVitalsInstrumentation,
  ViewInstrumentation,
  NavigationInstrumentation,
  FrustrationInstrumentation,
} from '@grafana/faro-web-sdk';
import { TracingInstrumentation } from '@grafana/faro-web-tracing';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { EchoSrvTransport } from './EchoSrvTransport';
import { GrafanaJavascriptAgentBackend, TRACKING_URLS } from './GrafanaJavascriptAgentBackend';
import { type GrafanaJavascriptAgentBackendOptions } from './types';

describe('GrafanaJavascriptAgentEchoBackend', () => {
  let mockedSetUser: jest.Mock;
  let initializeFaroMock: jest.SpyInstance<Faro, [config: BrowserConfig]>;

  beforeEach(() => {
    // arrange
    mockedSetUser = jest.fn();
    const mockedInstrumentationsForConfig: Instrumentation[] = [];
    const mockedInstrumentations = {
      add: jest.fn(),
      instrumentations: mockedInstrumentationsForConfig,
      remove: jest.fn(),
    };
    const mockedInternalLogger = {
      prefix: 'Faro',
      debug: jest.fn(),
      info: jest.fn(),
      warn: jest.fn(),
      error: jest.fn(),
    };

    initializeFaroMock = jest.spyOn(faroWebSdkModule, 'initializeFaro').mockReturnValue({
      ...faroWebSdkModule.faro,
      api: {
        ...faroWebSdkModule.faro.api,
        setUser: mockedSetUser,
      },
      config: {
        ...faroWebSdkModule.faro.config,
        instrumentations: mockedInstrumentationsForConfig,
      },
      instrumentations: mockedInstrumentations,
      internalLogger: mockedInternalLogger,
    });
  });

  afterEach(() => {
    jest.resetAllMocks();
    jest.resetModules();
    jest.clearAllMocks();
  });

  const buildInfo: BuildInfo = {
    buildstamp: 12345,
    version: '1.0',
    commit: 'abcd123',
    commitShort: 'abc',
    env: 'production',
    versionString: 'Grafana v1.0 (abcd123)',
    edition: GrafanaEdition.OpenSource,
    latestVersion: 'ba',
    hasUpdate: false,
    hideVersion: false,
  };

  const options: GrafanaJavascriptAgentBackendOptions = {
    customEndpoint: '/log-grafana-javascript-agent',

    consoleInstrumentalizationEnabled: true,
    performanceInstrumentalizationEnabled: true,
    cspInstrumentalizationEnabled: true,
    tracingInstrumentalizationEnabled: true,

    buildInfo: buildInfo,
    userIdentifier: 'abc123',
    ignoreUrls: [],
    botFilterEnabled: false,
  };

  it('will set up FetchTransport if customEndpoint is provided', () => {
    //act
    new GrafanaJavascriptAgentBackend(options);

    //assert
    expect(initializeFaroMock).toHaveBeenCalledTimes(1);
    expect(initializeFaroMock.mock.calls[0][0].transports?.length).toEqual(2);
    expect(initializeFaroMock.mock.calls[0][0].transports?.[0]).toBeInstanceOf(EchoSrvTransport);
    expect(initializeFaroMock.mock.calls[0][0].transports?.[0].getIgnoreUrls()).toEqual([
      /.*\/log-grafana-javascript-agent.*/,
      /\.(google-analytics|googletagmanager)\.com/,
      /frontend-metrics/,
      /\/collect(?:\/[\w]*)?$/,
    ]);
    expect(initializeFaroMock.mock.calls[0][0].transports?.[1]).toBeInstanceOf(FetchTransport);
    expect(initializeFaroMock.mock.calls[0][0].transports?.[1].getIgnoreUrls()).toEqual([
      '/log-grafana-javascript-agent',
    ]);
  });

  it('will initialize GrafanaJavascriptAgent and set user', async () => {
    //act
    new GrafanaJavascriptAgentBackend(options);

    //assert
    expect(initializeFaroMock).toHaveBeenCalledTimes(1);
    expect(initializeFaroMock).toHaveBeenCalledWith(
      expect.objectContaining({
        user: {
          id: 'abc123',
        },
      })
    );
  });

  test('will ensure the performance of TRACKING_URLS', async () => {
    // 10e6 is based on true events
    const longString = Array.from({ length: 10e6 }, () => Math.random().toString(36)[2]).join('');
    const maxExecutionTime = 500;

    const start = performance.now();
    TRACKING_URLS.some((u) => u && longString.match(u) !== null);
    const end = performance.now();
    expect(end - start).toBeLessThanOrEqual(maxExecutionTime);
  });

  it('registers Grafana Faro as the routing fallback provider', () => {
    new GrafanaJavascriptAgentBackend(options);

    const instrumentations = initializeFaroMock.mock.calls[0][0].instrumentations;
    const tracingInstrumentation = instrumentations?.find(
      (instrumentation) => instrumentation instanceof TracingInstrumentation
    );

    expect(tracingInstrumentation).toBeDefined();
    expect(Reflect.get(tracingInstrumentation!, 'options')).toEqual({ mode: 'routing', fallback: true });
  });

  it('correctly set instrumentation based on options', async () => {
    let opts = {
      ...options,
      consoleInstrumentalizationEnabled: false,
      performanceInstrumentalizationEnabled: false,
      cspInstrumentalizationEnabled: false,
      tracingInstrumentalizationEnabled: false,
    };
    new GrafanaJavascriptAgentBackend(opts);

    let lastInstrumentations = initializeFaroMock.mock.calls.at(-1)?.[0].instrumentations;
    expect(lastInstrumentations).toHaveLength(7);
    expect(lastInstrumentations).toEqual(
      expect.arrayContaining([
        expect.any(SessionInstrumentation),
        expect.any(UserActionInstrumentation),
        expect.any(ErrorsInstrumentation),
        expect.any(WebVitalsInstrumentation),
        expect.any(ViewInstrumentation),
        expect.any(NavigationInstrumentation),
        expect.any(FrustrationInstrumentation),
      ])
    );

    opts.tracingInstrumentalizationEnabled = true;
    new GrafanaJavascriptAgentBackend(opts);
    lastInstrumentations = initializeFaroMock.mock.calls.at(-1)?.[0].instrumentations;
    expect(lastInstrumentations).toHaveLength(8);
    expect(lastInstrumentations).toEqual(
      expect.arrayContaining([
        expect.any(SessionInstrumentation),
        expect.any(UserActionInstrumentation),
        expect.any(ErrorsInstrumentation),
        expect.any(WebVitalsInstrumentation),
        expect.any(ViewInstrumentation),
        expect.any(NavigationInstrumentation),
        expect.any(FrustrationInstrumentation),
        expect.any(TracingInstrumentation),
      ])
    );
  });

  // Faro treats trackResources as tri-state, so undefined must stay undefined rather
  // than collapsing to false, which would disable resource timings entirely.
  it.each([
    ['unset', undefined],
    ['true', true],
    ['false', false],
  ])('passes trackResources=%s through to Faro unchanged', (_name, trackResources) => {
    new GrafanaJavascriptAgentBackend({ ...options, trackResources });

    expect(initializeFaroMock.mock.calls[0][0].trackResources).toBe(trackResources);
  });

  it('should use a beforeSend handler', () => {
    new GrafanaJavascriptAgentBackend(options);

    expect(initializeFaroMock).toHaveBeenCalledTimes(1);
    expect(initializeFaroMock.mock.calls[0][0].beforeSend).toBeDefined();
  });

  describe('session replay', () => {
    let reactRoot: HTMLDivElement;

    beforeAll(() => {
      setTestFlags({ [FlagKeys.FaroSessionReplay]: true });
    });

    afterAll(() => {
      setTestFlags({});
    });

    beforeEach(() => {
      // Replay starts once React has rendered into #reactRoot.
      reactRoot = document.createElement('div');
      reactRoot.id = 'reactRoot';
      reactRoot.appendChild(document.createElement('main'));
      document.body.appendChild(reactRoot);
    });

    afterEach(() => {
      reactRoot.remove();
      delete window.__grafanaImageRendererMessageChannel;
    });

    const nextFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));

    it('records sessions for viewers when the flag is on', async () => {
      new GrafanaJavascriptAgentBackend(options);
      await nextFrame();

      const faro = initializeFaroMock.mock.results[0].value;
      expect(faro.instrumentations.add).toHaveBeenCalledWith(expect.any(ReplayInstrumentation));
      expect(Reflect.get(initializeFaroMock.mock.calls[0][0].transports![1], 'options')).toMatchObject({
        requestCompression: true,
      });
    });

    it('does not record image renderer captures', async () => {
      window.__grafanaImageRendererMessageChannel = jest.fn();

      new GrafanaJavascriptAgentBackend(options);
      await nextFrame();

      expect(initializeFaroMock).toHaveBeenCalledTimes(1);
      const faro = initializeFaroMock.mock.results[0].value;
      expect(faro.instrumentations.add).not.toHaveBeenCalled();
    });
  });
});
