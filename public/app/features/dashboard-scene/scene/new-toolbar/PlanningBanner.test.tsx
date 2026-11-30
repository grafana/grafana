import { act, render, screen } from '@testing-library/react';

import { SceneGridLayout } from '@grafana/scenes';

import { canEnterPlanComposer } from '../../composer/composerAccess';
import { useAssistantComposerEntry } from '../../composer/useAssistantComposerEntry';
import { DashboardScene } from '../DashboardScene';
import { DefaultGridLayoutManager } from '../layout-default/DefaultGridLayoutManager';
import { type DashboardPlanPreviewState } from '../types/dashboard';

import { PlanningBanner, resetOpenedPlansForTests } from './PlanningBanner';

jest.mock('../../composer/useAssistantComposerEntry', () => ({
  useAssistantComposerEntry: jest.fn(),
}));

jest.mock('../../composer/composerAccess', () => ({
  ...jest.requireActual('../../composer/composerAccess'),
  canEnterPlanComposer: jest.fn(),
}));

const request = jest.fn();

beforeEach(() => {
  request.mockReset();
  resetOpenedPlansForTests();
  jest.mocked(useAssistantComposerEntry).mockReturnValue({ request });
  jest.mocked(canEnterPlanComposer).mockReturnValue({ ok: true });
});

describe('PlanningBanner Composer', () => {
  it('opens Composer on the plan by itself, once, with no tool on', () => {
    const { rerender } = setup('plan-1');

    expect(request).toHaveBeenCalledTimes(1);
    expect(request).toHaveBeenCalledWith({ resource: 'plan', uid: 'plan-1' }, { assistantEdit: true });

    rerender();
    expect(request).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Composer' })).toBeInTheDocument();
  });

  it('leaves Composer closed once the user closes it', () => {
    const { dashboard } = setup('plan-1');
    act(() => dashboard.setState({ mode: 'composer' }));
    act(() => dashboard.setState({ mode: 'view' }));

    expect(request).toHaveBeenCalledTimes(1);
    // The button still opens it.
    act(() => screen.getByRole('button', { name: 'Composer' }).click());
    expect(request).toHaveBeenLastCalledWith({ resource: 'plan', uid: 'plan-1' });
  });

  it('opens it again for a new plan', () => {
    const { rerender } = setup('plan-1');

    rerender('plan-2');

    expect(request).toHaveBeenLastCalledWith({ resource: 'plan', uid: 'plan-2' }, { assistantEdit: true });
  });

  it('does not open it when Composer cannot open on the plan', () => {
    jest.mocked(canEnterPlanComposer).mockReturnValue({ ok: false, reason: 'unsupported' });

    setup('plan-1');

    expect(request).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Composer' })).not.toBeInTheDocument();
  });
});

function setup(planId: string) {
  const planning = (id: string): DashboardPlanPreviewState => ({
    phase: 'preview',
    planId: id,
    planTitle: 'Prometheus overview',
    onBuild: jest.fn(),
    onDismiss: jest.fn(),
  });
  const dashboard = new DashboardScene({
    title: 'Prometheus overview',
    meta: {},
    body: new DefaultGridLayoutManager({ grid: new SceneGridLayout({ children: [] }) }),
    planning: planning(planId),
  });
  dashboard.activate();

  const view = render(<PlanningBanner dashboard={dashboard} planning={planning(planId)} />);
  const rerender = (id = planId) => view.rerender(<PlanningBanner dashboard={dashboard} planning={planning(id)} />);

  return { dashboard, rerender };
}
