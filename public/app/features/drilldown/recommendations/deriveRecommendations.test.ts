import { type KgEntity, type KgInsight } from '../kg/kgTypes';

import { deriveRecommendations } from './deriveRecommendations';

function entity(id: number, name: string, insights: KgInsight[], overrides: Partial<KgEntity> = {}): KgEntity {
  return { id, name, type: 'Service', env: 'prod', properties: {}, insights, ...overrides };
}

const critical = (name: string): KgInsight => ({ name, severity: 'critical' });
const warning = (name: string): KgInsight => ({ name, severity: 'warning' });
const info = (name: string): KgInsight => ({ name, severity: 'info' });

function summary(recommendations: ReturnType<typeof deriveRecommendations>) {
  return recommendations.map((r) => `${r.entity.name}:${r.insight.name}:${r.otherInsightCount}`);
}

describe('deriveRecommendations', () => {
  it('recommends the most urgent insight of each service and counts the others', () => {
    const result = deriveRecommendations(
      [entity(1, 'banking', [info('LowTraffic'), critical('HighLatency'), warning('ErrorBurst')])],
      10
    );

    expect(summary(result)).toEqual(['banking:HighLatency:2']);
    expect(result[0].id).toBe(1);
    expect(result[0].insight).toEqual({ name: 'HighLatency', severity: 'critical' });
  });

  it('orders services critical, warning, info, then those whose insights carry no severity', () => {
    const result = deriveRecommendations(
      [
        entity(1, 'a-none', [{ name: 'Odd' }]),
        entity(2, 'b-info', [info('I')]),
        entity(3, 'c-critical', [critical('C')]),
        entity(4, 'd-warning', [warning('W')]),
      ],
      10
    );

    expect(summary(result)).toEqual(['c-critical:C:0', 'd-warning:W:0', 'b-info:I:0', 'a-none:Odd:0']);
  });

  it('puts the service with more further insights first when severities tie', () => {
    const result = deriveRecommendations(
      [
        entity(1, 'alpha', [warning('A')]),
        entity(2, 'beta', [warning('B'), info('B2'), info('B3')]),
        entity(3, 'gamma', [warning('G'), info('G2')]),
      ],
      10
    );

    expect(summary(result)).toEqual(['beta:B:2', 'gamma:G:1', 'alpha:A:0']);
  });

  it('orders by service name when severity and insight count tie', () => {
    const result = deriveRecommendations([entity(1, 'zeta', [warning('Z')]), entity(2, 'alpha', [warning('A')])], 10);

    expect(summary(result)).toEqual(['alpha:A:0', 'zeta:Z:0']);
  });

  it('picks the first insight by name when a service has several equally urgent ones', () => {
    const result = deriveRecommendations([entity(1, 'banking', [warning('Beta'), warning('Alpha')])], 10);

    expect(summary(result)).toEqual(['banking:Alpha:1']);
  });

  it('counts an insight that fired more than once as one, at its highest severity', () => {
    const result = deriveRecommendations(
      [entity(1, 'banking', [warning('HighLatency'), critical('HighLatency'), info('LowTraffic')])],
      10
    );

    expect(result[0].insight).toEqual({ name: 'HighLatency', severity: 'critical' });
    expect(result[0].otherInsightCount).toBe(1);
  });

  it('leaves out a service with no insights', () => {
    const result = deriveRecommendations([entity(1, 'quiet', []), entity(2, 'noisy', [warning('W')])], 10);

    expect(summary(result)).toEqual(['noisy:W:0']);
  });

  it('keeps the same service name from different scopes as separate recommendations', () => {
    const result = deriveRecommendations(
      [
        entity(1, 'banking', [warning('W')], { env: 'prod' }),
        entity(2, 'banking', [critical('C')], { env: 'staging' }),
      ],
      10
    );

    expect(result.map((r) => [r.id, r.entity.env])).toEqual([
      [2, 'staging'],
      [1, 'prod'],
    ]);
  });

  it('orders by id when two services tie on everything else, so the order never depends on the input order', () => {
    const result = deriveRecommendations(
      [entity(5, 'banking', [warning('W')], { env: 'staging' }), entity(2, 'banking', [warning('W')], { env: 'prod' })],
      10
    );

    expect(result.map((r) => r.id)).toEqual([2, 5]);
  });

  it('applies the limit after ranking, and returns nothing for a limit of zero or less', () => {
    const entities = [entity(1, 'a', [info('I')]), entity(2, 'b', [critical('C')]), entity(3, 'c', [warning('W')])];

    expect(summary(deriveRecommendations(entities, 2))).toEqual(['b:C:0', 'c:W:0']);
    expect(deriveRecommendations(entities, 0)).toEqual([]);
    expect(deriveRecommendations(entities, -1)).toEqual([]);
  });

  it('does not reorder the entities it was given', () => {
    const entities = [entity(1, 'a', [info('I')]), entity(2, 'b', [critical('C')])];

    deriveRecommendations(entities, 10);

    expect(entities.map((e) => e.id)).toEqual([1, 2]);
  });
});
