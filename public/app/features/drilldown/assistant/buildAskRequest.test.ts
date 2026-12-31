import { createAssistantContextItem } from '@grafana/assistant';

import { type KgEntity } from '../kg/kgTypes';

import { ASK_ORIGIN, buildAskRequest, DEFAULT_ASK_PROMPT } from './buildAskRequest';

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  createAssistantContextItem: jest.fn((type: string, params: unknown) => ({ type, params })),
}));

const createMock = jest.mocked(createAssistantContextItem);

const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

function entity(id: number, name: string, overrides: Partial<KgEntity> = {}): KgEntity {
  return { id, name, type: 'Service', properties: {}, insights: [], ...overrides };
}

function snapshot(): Record<string, unknown> {
  const params = createMock.mock.calls[0][1] as { data: Record<string, unknown> };
  return params.data;
}

describe('buildAskRequest', () => {
  beforeEach(() => {
    createMock.mockClear();
  });

  it('sends a typed question, trimmed, at once', () => {
    const request = buildAskRequest({
      typed: '  Why is banking erroring?  ',
      entities: [],
      all: [],
      complete: true,
      range,
    });

    expect(request.prompt).toBe('Why is banking erroring?');
    expect(request.autoSend).toBe(true);
    expect(request.origin).toBe(ASK_ORIGIN);
    expect(ASK_ORIGIN).toBe('grafana/drilldown-home/ask');
  });

  it.each(['', '   '])('opens on the default question without sending it when the input is %j', (typed) => {
    const request = buildAskRequest({ typed, entities: [], all: [], complete: true, range });

    expect(request.prompt).toBe('What needs my attention right now, and where should I start?');
    expect(DEFAULT_ASK_PROMPT).toBe('What needs my attention right now, and where should I start?');
    expect(request.autoSend).toBe(false);
  });

  it('attaches one snapshot of the page with counts, the top services and the window', () => {
    const entities = [
      entity(1, 'banking', {
        env: 'prod',
        site: 'us-east',
        namespace: 'shop',
        severity: 'critical',
        insights: [{ name: 'HighLatency', severity: 'critical', category: 'Saturation' }],
      }),
      entity(2, 'payments', {
        env: 'prod',
        severity: 'warning',
        insights: [{ name: 'ErrorBurst', severity: 'warning' }],
      }),
      entity(3, 'ledger', { env: 'prod', severity: 'warning' }),
      entity(4, 'quiet'),
    ];

    const request = buildAskRequest({ typed: '', entities, all: entities, complete: false, range });

    expect(request.context).toHaveLength(1);
    expect(createMock.mock.calls[0][0]).toBe('structured');
    expect(createMock.mock.calls[0][1]).toMatchObject({ title: 'Drilldown home', bypassLimits: true });
    expect(snapshot()).toEqual({
      totalServices: 4,
      criticalServices: 1,
      warningServices: 2,
      isPartialList: true,
      topServices: [
        {
          name: 'banking',
          scope: { env: 'prod', site: 'us-east', namespace: 'shop' },
          severity: 'critical',
          insights: [{ name: 'HighLatency', severity: 'critical' }],
        },
        {
          name: 'payments',
          scope: { env: 'prod', site: undefined, namespace: undefined },
          severity: 'warning',
          insights: [{ name: 'ErrorBurst', severity: 'warning' }],
        },
        { name: 'ledger', scope: { env: 'prod' }, severity: 'warning', insights: [] },
        { name: 'quiet', scope: {}, severity: undefined, insights: [] },
      ],
      selectedWindow: {
        from: 1_700_000_040_000,
        to: 1_700_003_640_000,
        fromRfc3339: '2023-11-14T22:14:00.000Z',
        toRfc3339: '2023-11-14T23:14:00.000Z',
      },
      instructions: [
        'The user asked a question from the Drilldown home page. The services above are what the home page listed, most urgent first.',
        '',
        '- topServices carries the scope of each service. A service name can exist in several scopes, so use the scope when calling tools about a service.',
        '- totalServices counts the services the search returned. When isPartialList is true the search returned only part of the services, so a service that is not listed may exist.',
        '- selectedWindow is the window the home page showed. Use it as the analysis window for this question.',
      ].join('\n'),
    });
  });

  it('lists the first five services and the first three insights of each', () => {
    const insights = ['A', 'B', 'C', 'D'].map((name) => ({ name }));
    const entities = ['s1', 's2', 's3', 's4', 's5', 's6'].map((name, index) => entity(index, name, { insights }));

    buildAskRequest({ typed: '', entities, all: entities, complete: true, range });

    const top = snapshot().topServices as Array<{ name: string; insights: Array<{ name: string }> }>;
    expect(top.map((service) => service.name)).toEqual(['s1', 's2', 's3', 's4', 's5']);
    expect(top[0].insights.map((insight) => insight.name)).toEqual(['A', 'B', 'C']);
    expect(snapshot().totalServices).toBe(6);
  });

  it('counts every service the search returned, and lists only the ones the page shows', () => {
    const all = [
      entity(1, 'a', { severity: 'critical' }),
      entity(2, 'b', { severity: 'warning' }),
      entity(3, 'c', { severity: 'critical' }),
      entity(4, 'd', { severity: 'warning' }),
      entity(5, 'e'),
    ];
    const listed = [all[3], all[0], all[1]];

    buildAskRequest({ typed: '', entities: listed, all, complete: true, range });

    expect(snapshot()).toMatchObject({
      totalServices: 5,
      criticalServices: 2,
      warningServices: 2,
      isPartialList: false,
    });
    const top = snapshot().topServices as Array<{ name: string }>;
    expect(top.map((service) => service.name)).toEqual(['d', 'a', 'b']);
  });

  it('reports a complete list as not partial and an empty page with zero counts', () => {
    buildAskRequest({ typed: '', entities: [], all: [], complete: true, range });

    expect(snapshot()).toMatchObject({
      totalServices: 0,
      criticalServices: 0,
      warningServices: 0,
      isPartialList: false,
      topServices: [],
    });
  });
});
