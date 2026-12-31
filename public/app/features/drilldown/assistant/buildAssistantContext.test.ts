import { createAssistantContextItem } from '@grafana/assistant';

import { type KgEntity } from '../kg/kgTypes';

import { buildInsightRequest, RECOMMENDATION_ORIGIN } from './buildAssistantContext';

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  createAssistantContextItem: jest.fn((type: string, params: unknown) => ({ type, params })),
}));

const createMock = jest.mocked(createAssistantContextItem);

const entity: KgEntity = {
  id: 1,
  name: 'banking',
  type: 'Service',
  env: 'prod',
  site: 'us-east',
  namespace: 'shop',
  properties: { team: 'payments', replicas: 3 },
  insights: [],
};

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

describe('buildInsightRequest', () => {
  beforeEach(() => {
    createMock.mockClear();
  });

  it('asks about the insight on the entity within the page window', () => {
    const request = buildInsightRequest(
      entity,
      { name: 'HighLatency', category: 'Saturation', severity: 'critical' },
      range
    );

    expect(request.origin).toBe(RECOMMENDATION_ORIGIN);
    expect(request.origin).toBe('grafana/drilldown-home/recommendation');
    expect(request.prompt).toBe(
      'Analyze the insight "HighLatency" for entity banking (Service). Focus on its health, assertions, and related issues. Restrict the analysis to the selected window from the attached context.'
    );
  });

  it('attaches the entity with its full scope and properties', () => {
    buildInsightRequest(entity, { name: 'HighLatency' }, range);

    expect(createMock).toHaveBeenNthCalledWith(1, 'entity', {
      type: 'Service',
      name: 'banking',
      scope: { env: 'prod', site: 'us-east', namespace: 'shop' },
      properties: { team: 'payments', replicas: 3 },
    });
  });

  it('attaches the insight, the entity scope and the window in milliseconds and RFC 3339', () => {
    buildInsightRequest(entity, { name: 'HighLatency', category: 'Saturation', severity: 'critical' }, range);

    expect(createMock).toHaveBeenNthCalledWith(2, 'structured', {
      title: 'Insight: HighLatency',
      bypassLimits: true,
      data: {
        insight: { name: 'HighLatency', category: 'Saturation', severity: 'critical' },
        entity: { name: 'banking', type: 'Service', scope: { env: 'prod', site: 'us-east', namespace: 'shop' } },
        selectedWindow: {
          from: 1_700_000_040_000,
          to: 1_700_003_640_000,
          fromRfc3339: '2023-11-14T22:14:00.000Z',
          toRfc3339: '2023-11-14T23:14:00.000Z',
        },
        instructions: [
          'The user clicked Analyze on a recommendation on the Drilldown home page. The insight above is the subject of the question.',
          '',
          '- The entity in this context, with its scope, is the one to analyze. Its scope takes precedence over any scope in the page context for tool calls about it.',
          '- selectedWindow is the window the home page showed. Use it as the analysis window for this question.',
        ].join('\n'),
      },
    });
  });

  it('returns the two context items in order', () => {
    const request = buildInsightRequest(entity, { name: 'HighLatency' }, range);

    expect(request.context).toEqual([
      { type: 'entity', params: expect.objectContaining({ name: 'banking' }) },
      { type: 'structured', params: expect.objectContaining({ title: 'Insight: HighLatency' }) },
    ]);
  });

  it('sends only the scope fields the entity has, and none for an entity without a scope', () => {
    buildInsightRequest({ ...entity, env: 'prod', site: undefined, namespace: '' }, { name: 'A' }, range);
    buildInsightRequest({ ...entity, env: undefined, site: undefined, namespace: undefined }, { name: 'A' }, range);

    expect(createMock.mock.calls[0][1]).toMatchObject({ scope: { env: 'prod' } });
    expect(createMock.mock.calls[2][1]).toMatchObject({ scope: undefined });
  });

  it('keeps the insight fields it does not have as undefined', () => {
    buildInsightRequest(entity, { name: 'HighLatency' }, range);

    expect(createMock.mock.calls[1][1]).toMatchObject({
      data: { insight: { name: 'HighLatency', category: undefined, severity: undefined } },
    });
  });

  it('passes no mode, so the Assistant chooses its own', () => {
    const request = buildInsightRequest(entity, { name: 'HighLatency' }, range);

    expect(Object.keys(request).sort()).toEqual(['context', 'origin', 'prompt']);
  });
});
