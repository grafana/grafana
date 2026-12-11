import { act, render, screen } from 'test/test-utils';

import { AdHocFiltersVariable, SceneVariableSet } from '@grafana/scenes';

import { DashboardScene } from '../DashboardScene';

import { DashboardFiltersOverviewDrawer } from './DashboardFiltersOverviewDrawer';

describe('DashboardFiltersOverviewDrawer', () => {
  it('does not crash with React error #310 when the dashboard becomes available after the first render', async () => {
    const dashboard = new DashboardScene({
      $variables: new SceneVariableSet({
        variables: [
          new AdHocFiltersVariable({
            name: 'Filters',
            filters: [],
            defaultKeys: [{ text: 'foo', value: 'foo' }],
          }),
        ],
      }),
    });

    const drawer = new DashboardFiltersOverviewDrawer({});
    // Parent the drawer under the dashboard without activating it, mirroring
    // the overlay mount path where the renderer can run before activation
    // resolves the dashboard (see #139786).
    dashboard.showModal(drawer);

    // Render the drawer component directly (not via SceneComponentWrapper,
    // which activates the model before the first render) so the first render
    // runs while getDashboard() still returns undefined.
    const Renderer = DashboardFiltersOverviewDrawer.Component;
    const { rerender, unmount } = render(<Renderer model={drawer} />);

    expect(screen.queryByText('Edit filters')).not.toBeInTheDocument();

    // Activating the drawer resolves the dashboard; the next render must not
    // change the number of hooks called (React error #310 before the fix).
    let deactivate: () => void = () => {};
    await act(async () => {
      deactivate = drawer.activate();
    });
    rerender(<Renderer model={drawer} />);

    expect(await screen.findByText('Edit filters')).toBeVisible();

    unmount();
    act(() => {
      deactivate();
    });
  });
});
