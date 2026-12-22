import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ComponentProps } from 'react';
import type AutoSizer from 'react-virtualized-auto-sizer';

import { type DataQueryRequest, EventBusSrv } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { FlagKeys } from '@grafana/runtime/internal';
import { CustomVariable } from '@grafana/scenes';
import { TemplateSrv } from 'app/features/templating/template_srv';
import { addListener } from 'app/types/store';

import { type LokiQuery } from '../../loki-helpers/types';
import { addExploreVariable, removeExploreVariable, variablesUpdatedAction } from '../state/variables';
import { constructAbsoluteUrl } from '../utils/links';

import { makeLogsQueryResponse } from './helper/query';
import { setupExplore, tearDown, waitForExplore } from './helper/setup';

const testEventBus = new EventBusSrv();
const FEATURE_FLAGS = { [FlagKeys.GrafanaExploreVariables]: true };

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getAppEvents: () => testEventBus,
}));

jest.mock('app/core/services/context_srv', () => ({
  contextSrv: {
    ...jest.requireActual('app/core/services/context_srv').contextSrv,
    hasPermission: () => true,
    getValidIntervals: (defaultIntervals: string[]) => defaultIntervals,
  },
}));

jest.mock('react-virtualized-auto-sizer', () => {
  return {
    __esModule: true,
    default(props: ComponentProps<typeof AutoSizer>) {
      return (
        <div>
          {props.children({
            width: 1000,
            scaledWidth: 1000,
            scaledHeight: 1000,
            height: 1000,
          })}
        </div>
      );
    },
  };
});

jest.mock('../hooks/useExplorePageTitle', () => ({
  useExplorePageTitle: jest.fn(),
}));

function getFirstPaneId(store: ReturnType<typeof setupExplore>['store']): string {
  return Object.keys(store.getState().explore.panes)[0];
}

describe('Explore: variables integration', () => {
  const templateSrv = new TemplateSrv();

  afterEach(() => {
    tearDown();
  });

  it('hides variable UI and ignores URL variables when the feature toggle is disabled', async () => {
    const { datasources, store } = setupExplore({
      urlParams: {
        schemaVersion: 1,
        panes: JSON.stringify({
          aaa: {
            datasource: 'loki',
            queries: [{ refId: 'A', expr: '{job="$job"}' }],
            range: { from: '1600000000000', to: '1700000000000' },
            variables: [{ name: 'job', query: 'foo,bar', value: 'foo', text: 'foo' }],
          },
        }),
      },
    });
    (datasources.loki.query as jest.Mock).mockImplementation(() => makeLogsQueryResponse());

    await waitForExplore();

    expect(screen.queryByText('Add variable')).not.toBeInTheDocument();
    expect(screen.queryByText('Manage variables')).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Explore variables' })).not.toBeInTheDocument();
    expect(store.getState().explore.panes['aaa']?.variableSet.state.variables).toHaveLength(0);
  });

  it('runs queries exactly once when loading from a URL with variables', async () => {
    const interpolatedQueries: string[] = [];
    const { datasources } = setupExplore({
      featureFlags: FEATURE_FLAGS,
      urlParams: {
        schemaVersion: 1,
        panes: JSON.stringify({
          aaa: {
            datasource: 'loki',
            queries: [{ refId: 'A', expr: '{job="$job"}' }],
            range: { from: '1600000000000', to: '1700000000000' },
            variables: [{ name: 'job', query: 'foo,bar', value: 'bar', text: 'bar' }],
          },
        }),
      },
    });

    (datasources.loki.query as jest.Mock).mockImplementation((request: DataQueryRequest<LokiQuery>) => {
      const expr = request.targets[0]?.expr;
      if (expr && request.scopedVars?.__sceneObject) {
        interpolatedQueries.push(templateSrv.replace(expr, request.scopedVars));
      }
      return makeLogsQueryResponse();
    });

    await waitForExplore();

    await waitFor(() => {
      expect(screen.getByRole('region', { name: 'Explore variables' })).toBeInTheDocument();
    });

    expect(datasources.loki.query).toHaveBeenCalledTimes(1);
    expect(interpolatedQueries).toEqual(['{job="bar"}']);
  });

  it('interpolates variable values into queries and reruns when value changes', async () => {
    const interpolatedQueries: string[] = [];
    const { datasources, store } = setupExplore({
      featureFlags: FEATURE_FLAGS,
      urlParams: {
        schemaVersion: 1,
        panes: JSON.stringify({
          aaa: {
            datasource: 'loki',
            queries: [{ refId: 'A', expr: '{job=~"$job"}' }],
            range: { from: '1600000000000', to: '1700000000000' },
          },
        }),
      },
    });

    (datasources.loki.query as jest.Mock).mockImplementation((request: DataQueryRequest<LokiQuery>) => {
      const expr = request.targets[0]?.expr;
      if (expr && request.scopedVars?.__sceneObject) {
        interpolatedQueries.push(templateSrv.replace(expr, request.scopedVars));
      }
      return makeLogsQueryResponse();
    });

    await waitForExplore();

    const exploreId = getFirstPaneId(store);
    const variable = new CustomVariable({
      name: 'job',
      query: 'foo,bar',
      value: 'foo',
      text: 'foo',
    });
    await act(async () => {
      store.dispatch(addExploreVariable({ exploreId, variable }));
    });

    await waitFor(() => {
      expect(screen.getByRole('region', { name: 'Explore variables' })).toBeInTheDocument();
      expect(screen.getByText('job')).toBeInTheDocument();
    });

    await act(async () => {
      variable.changeValueTo('bar', 'bar', true);
    });

    await waitFor(() => {
      expect(interpolatedQueries).toContain('{job=~"bar"}');
    });
  });

  it('reruns queries when custom allValue changes while All is selected', async () => {
    const user = userEvent.setup();
    const interpolatedQueries: string[] = [];
    const { datasources, store } = setupExplore({
      featureFlags: FEATURE_FLAGS,
      urlParams: {
        schemaVersion: 1,
        panes: JSON.stringify({
          aaa: {
            datasource: 'loki',
            queries: [{ refId: 'A', expr: '{job=~"$job"}' }],
            range: { from: '1600000000000', to: '1700000000000' },
            variables: [
              {
                name: 'job',
                query: 'foo,bar',
                includeAll: true,
                allValue: '.*',
                value: '$__all',
                text: 'All',
              },
            ],
          },
        }),
      },
    });

    (datasources.loki.query as jest.Mock).mockImplementation((request: DataQueryRequest<LokiQuery>) => {
      const expr = request.targets[0]?.expr;
      if (expr && request.scopedVars?.__sceneObject) {
        interpolatedQueries.push(templateSrv.replace(expr, request.scopedVars));
      }
      return makeLogsQueryResponse();
    });

    await waitForExplore();
    await waitFor(() => {
      expect(interpolatedQueries).toContain('{job=~".*"}');
    });
    const callsBeforeEdit = (datasources.loki.query as jest.Mock).mock.calls.length;

    await user.click(screen.getByText('Manage variables'));
    await user.click(await screen.findByRole('button', { name: 'Edit job' }));

    const allValueInput = await screen.findByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsCustomAllInput
    );
    await user.clear(allValueInput);
    await user.type(allValueInput, '.+');
    await user.tab();

    await waitFor(() => {
      expect((datasources.loki.query as jest.Mock).mock.calls.length).toBeGreaterThan(callsBeforeEdit);
      expect(interpolatedQueries).toContain('{job=~".+"}');
    });
    expect(store.getState().explore.panes['aaa']?.variableSet.state.variables[0].state.name).toBe('job');
  });

  it('dispatches variablesUpdatedAction with replaceHistory on editor edits and avoids pushing extra history entries', async () => {
    const user = userEvent.setup();
    const { datasources, store, location } = setupExplore({ featureFlags: FEATURE_FLAGS });
    (datasources.loki.query as jest.Mock).mockImplementation(() => makeLogsQueryResponse());

    await waitForExplore();

    const exploreId = getFirstPaneId(store);
    const variable = new CustomVariable({ name: 'env', query: 'dev,prod', value: 'dev', text: 'dev' });
    await act(async () => {
      store.dispatch(addExploreVariable({ exploreId, variable }));
    });

    // Wait for the add-variable history push to settle before measuring edit history entries
    await waitFor(() => {
      const search = location.getSearchObject();
      const panes = typeof search.panes === 'string' ? JSON.parse(search.panes) : {};
      expect(panes[exploreId]?.variables?.[0]?.name).toBe('env');
    });
    const historyLengthAfterAdd = location.getHistory().length;
    const dispatchedVariableUpdates: unknown[] = [];
    store.dispatch(
      addListener({
        predicate: (action) => variablesUpdatedAction.match(action),
        effect: (action) => {
          dispatchedVariableUpdates.push(action);
        },
      })
    );

    await user.click(screen.getByText('Manage variables'));
    await user.click(await screen.findByRole('button', { name: 'Edit env' }));

    const nameInput = await screen.findByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.generalNameInputV2
    );
    const labelInput = screen.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.generalLabelInputV2
    );

    await user.clear(nameInput);
    await user.type(nameInput, 'environment');
    await user.type(labelInput, 'Environment');
    await user.tab();

    // ExploreToolbar's stateSub must dispatch replaceHistory: true for definition edits
    expect(dispatchedVariableUpdates).toContainEqual(variablesUpdatedAction({ exploreId, replaceHistory: true }));

    // Absolute share URL reflects the edit immediately
    const absUrl = constructAbsoluteUrl(store.getState().explore.panes);
    expect(decodeURIComponent(absUrl)).toContain('"name":"environment"');
    expect(decodeURIComponent(absUrl)).toContain('"label":"Environment"');

    // Browser URL syncs the edit via replace (no extra history entries per keystroke)
    await waitFor(() => {
      const search = location.getSearchObject();
      const panes = typeof search.panes === 'string' ? JSON.parse(search.panes) : {};
      expect(panes[exploreId]?.variables).toEqual([
        { name: 'environment', label: 'Environment', query: 'dev,prod', value: 'dev', text: 'dev' },
      ]);
    });
    expect(location.getHistory().length).toBe(historyLengthAfterAdd);
  });

  it('keeps variables isolated between split panes and removes them cleanly on delete', async () => {
    const { datasources, store } = setupExplore({
      featureFlags: FEATURE_FLAGS,
      urlParams: {
        schemaVersion: 1,
        panes: JSON.stringify({
          aaa: {
            datasource: 'loki',
            queries: [{ refId: 'A', expr: '{env="$env"}' }],
            range: { from: '1600000000000', to: '1700000000000' },
          },
          bbb: {
            datasource: 'loki',
            queries: [{ refId: 'B', expr: '{env="$env"}' }],
            range: { from: '1600000000000', to: '1700000000000' },
          },
        }),
      },
    });
    (datasources.loki.query as jest.Mock).mockImplementation(() => makeLogsQueryResponse());

    await waitForExplore();

    await act(async () => {
      store.dispatch(
        addExploreVariable({
          exploreId: 'aaa',
          variable: new CustomVariable({ name: 'leftOnly', query: 'a,b', value: 'a', text: 'a' }),
        })
      );
    });

    expect(store.getState().explore.panes['aaa']?.variableSet.state.variables).toHaveLength(1);
    expect(store.getState().explore.panes['bbb']?.variableSet.state.variables).toHaveLength(0);

    await act(async () => {
      store.dispatch(removeExploreVariable({ exploreId: 'aaa', name: 'leftOnly' }));
    });

    expect(store.getState().explore.panes['aaa']?.variableSet.state.variables).toHaveLength(0);
  });
});
