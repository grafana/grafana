import { stubDatasource, stubSolution } from '../solutions/test-utils';
import { type SolutionOffer } from '../solutions/types';

import { resolveOverviewCard } from './solutionGroups';

const offer: SolutionOffer = {
  availability: 'enable',
  description: 'Connect Prometheus-compatible metrics.',
  cta: { label: 'Enable', href: '/plugins/grafana-metricsdrilldown-app/', action: 'enable' },
};

describe('resolveOverviewCard', () => {
  it('places a solution that has both a datasource and an offer as live', async () => {
    const live = stubSolution('metrics', {
      datasource: async () => stubDatasource,
      needsAttention: async () => true,
      offer: async () => offer,
    });

    await expect(resolveOverviewCard(live)).resolves.toEqual({
      card: { solution: live, kind: 'live', needsAttention: true },
      unread: false,
    });
  });

  it('offers a solution with no data to show, and places none that has no offer either', async () => {
    const unset = stubSolution('metrics', { offer: async () => offer });
    const nothing = stubSolution('logs');

    await expect(resolveOverviewCard(unset)).resolves.toEqual({
      card: { solution: unset, kind: 'offer', offer },
      unread: false,
    });
    await expect(resolveOverviewCard(nothing)).resolves.toEqual({ card: null, unread: false });
  });

  it('marks as unread a solution that could not say whether it has data to show', async () => {
    const failed = stubSolution('metrics', { datasource: () => Promise.reject(new Error('probe failed')) });

    await expect(resolveOverviewCard(failed)).resolves.toEqual({ card: null, unread: true });
  });
});
