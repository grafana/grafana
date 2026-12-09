import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { RelaxedBadge } from './RelaxedBadge';
import { type PanelState } from './usePanelSeries';

const series = [{ name: 'a', times: [1], values: [2] }];
const namespace = { key: 'namespace', value: 'shop', operator: '=' as const, kind: 'label' as const };

const matched = (step: NonNullable<Extract<PanelState, { status: 'data' }>['step']>): PanelState => ({
  status: 'data',
  series,
  step,
});

describe('RelaxedBadge', () => {
  it('shows nothing when the first step found the data', () => {
    const { container } = render(
      <RelaxedBadge
        state={matched({
          index: 0,
          meta: { kind: 'full', dropped: [] },
          selector: 'job="x"',
          tried: [{ kind: 'full', dropped: [] }],
        })}
      />
    );

    expect(container).toBeEmptyDOMElement();
  });

  it('shows nothing for a panel with no data or no step', () => {
    expect(render(<RelaxedBadge state={{ status: 'loading' }} />).container).toBeEmptyDOMElement();
    expect(render(<RelaxedBadge state={{ status: 'data', series }} />).container).toBeEmptyDOMElement();
  });

  it('shows the badge when a later step found the data, and lists what was left out, sent and tried on hover', async () => {
    const user = userEvent.setup();
    render(
      <RelaxedBadge
        state={matched({
          index: 1,
          meta: { kind: 'drop', dropped: [namespace] },
          selector: 'job="x"',
          tried: [
            { kind: 'full', dropped: [] },
            { kind: 'drop', dropped: [namespace] },
          ],
        })}
      />
    );

    await user.hover(screen.getByText('Relaxed query'));

    expect(await screen.findByText('Left out: namespace="shop"')).toBeInTheDocument();
    expect(screen.getByText('Sent: job="x"')).toBeInTheDocument();
    expect(screen.getByText('Steps tried: Full label set, Without namespace')).toBeInTheDocument();
  });

  it('shows the badge for a swap step, which leaves nothing out', () => {
    render(
      <RelaxedBadge
        state={matched({
          index: 2,
          meta: { kind: 'rename', role: 'cluster', field: 'k8s_cluster_name', dropped: [] },
          selector: 'k8s_cluster_name="ops"',
          tried: [],
        })}
      />
    );

    expect(screen.getByText('Relaxed query')).toBeInTheDocument();
  });
});
