import { performance as nodePerformance } from 'node:perf_hooks';

import { type performanceUtils } from '@grafana/scenes';

import { ScenePerformanceLogger } from './ScenePerformanceLogger';
import { getTimeSinceBoot } from './performanceUtils';

// jsdom's performance has no User Timing buffer, so use Node's real implementation.
const jsdomPerformance = global.performance;

beforeAll(() => {
  Object.defineProperty(global, 'performance', { value: nodePerformance, configurable: true, writable: true });
});

afterAll(() => {
  Object.defineProperty(global, 'performance', { value: jsdomPerformance, configurable: true, writable: true });
});

afterEach(() => {
  jest.restoreAllMocks();
  performance.clearMarks();
  performance.clearMeasures();
});

function scenesEntries(type: 'mark' | 'measure') {
  return performance.getEntriesByType(type).filter(({ name }) => name.startsWith('scenes.'));
}

function panelEvent(
  operation: performanceUtils.PanelPerformanceData['operation'],
  overrides: Partial<performanceUtils.PanelPerformanceData> = {}
): performanceUtils.PanelPerformanceData {
  return {
    panelId: '1',
    panelKey: 'panel-1',
    pluginId: 'timeseries',
    operation,
    operationId: `${operation}-op`,
    timestamp: 10,
    metadata: { queryId: 'q1', transformationId: 'organize' },
    ...overrides,
  } as performanceUtils.PanelPerformanceData;
}

function runRefresh(logger: ScenePerformanceLogger, index: number) {
  const operationId = `refresh-${index}`;
  const base = index * 100;

  logger.onDashboardInteractionStart({ interactionType: 'refresh', operationId, timestamp: base });
  logger.onDashboardInteractionMilestone({
    interactionType: 'refresh',
    operationId,
    milestone: 'queries-started',
    timestamp: base + 1,
  });
  logger.onQueryStart({ operationId, queryId: `q-${index}`, queryType: 'prom', origin: 'panel-1', timestamp: base });
  logger.onQueryComplete({
    operationId,
    queryId: `q-${index}`,
    queryType: 'prom',
    origin: 'panel-1',
    timestamp: base + 20,
    duration: 20,
  });

  for (const operation of ['query', 'plugin-load', 'fieldConfig', 'render', 'transform'] as const) {
    const opId = `${operation}-${index}`;
    logger.onPanelOperationStart(panelEvent(operation, { operationId: opId, timestamp: base + 30 }));
    logger.onPanelOperationComplete(panelEvent(operation, { operationId: opId, timestamp: base + 40, duration: 10 }));
  }

  // A panel operation that never completes (e.g. cancelled by the next refresh).
  logger.onPanelOperationStart(panelEvent('render', { panelKey: 'panel-2', operationId: `cancelled-${index}` }));

  logger.onDashboardInteractionComplete({
    interactionType: 'refresh',
    operationId,
    timestamp: base + 50,
    duration: 50,
    longFramesCount: 0,
    longFramesTotalTime: 0,
  });
}

describe('ScenePerformanceLogger', () => {
  it('does not keep scenes entries in the performance timeline across refreshes', () => {
    const logger = new ScenePerformanceLogger();
    performance.mark('unrelated');

    for (let i = 0; i < 50; i++) {
      runRefresh(logger, i);
    }

    expect(scenesEntries('mark')).toHaveLength(0);
    expect(scenesEntries('measure')).toHaveLength(0);
    expect(performance.getEntriesByName('unrelated', 'mark')).toHaveLength(1);
  });

  it('measures the span from the completion event', () => {
    const measureSpy = jest.spyOn(performance, 'measure');
    const logger = new ScenePerformanceLogger();

    logger.onPanelOperationComplete(panelEvent('render', { timestamp: 100, duration: 25 }));
    logger.onDashboardInteractionComplete({
      interactionType: 'refresh',
      operationId: 'op',
      timestamp: 200,
      duration: 150,
      longFramesCount: 0,
      longFramesTotalTime: 0,
    });

    expect(measureSpy).toHaveBeenCalledWith('scenes.panel.render.duration.panel-1.render-op', { start: 75, end: 100 });
    expect(measureSpy).toHaveBeenCalledWith('scenes.dashboard.interaction.duration.op', { start: 50, end: 200 });
  });

  it('skips the measure when the completion event has no duration', () => {
    const measureSpy = jest.spyOn(performance, 'measure');
    const logger = new ScenePerformanceLogger();

    logger.onPanelOperationComplete(panelEvent('render', { timestamp: 100, duration: undefined }));

    expect(measureSpy).not.toHaveBeenCalled();
  });
});

describe('getTimeSinceBoot', () => {
  it('returns the time since the boot mark without accumulating measures', () => {
    performance.mark('frontend_boot_js_done_time_seconds', { startTime: 0 });

    for (let i = 0; i < 10; i++) {
      expect(getTimeSinceBoot()).toBeGreaterThan(0);
    }

    expect(performance.getEntriesByName('time_since_boot', 'measure')).toHaveLength(0);
    expect(performance.getEntriesByName('frontend_boot_js_done_time_seconds', 'mark')).toHaveLength(1);
  });
});
