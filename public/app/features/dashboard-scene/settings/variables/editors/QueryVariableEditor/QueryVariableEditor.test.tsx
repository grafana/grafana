import { getByRole, render, renderHook, screen, act, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import * as React from 'react';
import { lastValueFrom, of } from 'rxjs';
import { seedDataSources } from 'test/helpers/seedDataSources';

import {
  VariableSupportType,
  type PanelData,
  LoadingState,
  toDataFrame,
  getDefaultTimeRange,
  FieldType,
  type DataSourceApi,
  type DataSourceRef,
  type ScopedVars,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
// eslint-disable-next-line @grafana/no-get-data-source-srv -- The picker still resolves its current value through this service.
import { getDataSourceInstance, getDataSourceSrv, setRunRequest } from '@grafana/runtime';
import {
  DataSourceVariable,
  QueryVariable,
  SafeSerializableSceneObject,
  sceneGraph,
  SceneTimeRange,
  SceneVariableSet,
  TextBoxVariable,
} from '@grafana/scenes';
import { VariableRefresh, VariableSort } from '@grafana/schema';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { mockDataSource } from 'app/features/alerting/unified/testSetup/mockDataSource';
import { OptionsPaneCategoryDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneCategoryDescriptor';
import { LegacyVariableQueryEditor } from 'app/features/variables/editor/LegacyVariableQueryEditor';
import { type VariableQueryEditorProps } from 'app/features/variables/types';

import { DashboardScene } from '../../../../scene/DashboardScene';
import { AutoGridLayoutManager } from '../../../../scene/layout-auto-grid/AutoGridLayoutManager';
import { RowItem } from '../../../../scene/layout-rows/RowItem';
import { RowsLayoutManager } from '../../../../scene/layout-rows/RowsLayoutManager';

import { QueryVariableEditor, Editor } from './QueryVariableEditor';
import { getQueryVariableOptions } from './getQueryVariableOptions';
import { useDraftVariable } from './useDraftVariable';

const defaultDatasource = mockDataSource(
  {
    name: 'Default Test Data Source',
    type: 'test',
  },
  // The data source list only holds plugins with at least one capability
  { metrics: true }
);

const promDatasource = mockDataSource(
  {
    name: 'Prometheus',
    type: 'prometheus',
  },
  // The data source list only holds plugins with at least one capability
  { metrics: true }
);

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: jest.fn(() => ({
    get: async () => ({
      ...defaultDatasource,
      variables: {
        getType: () => VariableSupportType.Custom,
        query: jest.fn(),
        editor: jest.fn().mockImplementation(LegacyVariableQueryEditor),
        getDefaultQuery: () => 'default-query',
      },
    }),
    getList: () => [defaultDatasource, promDatasource],
    getInstanceSettings: () => ({ ...defaultDatasource }),
  })),
  getDataSourceInstance: jest.fn(async () => ({
    ...defaultDatasource,
    variables: {
      getType: () => VariableSupportType.Custom,
      query: jest.fn(),
      editor: jest.fn().mockImplementation(LegacyVariableQueryEditor),
      getDefaultQuery: () => 'default-query',
    },
  })),
  getDataSourceInstanceSettings: jest.fn(async () => ({ ...defaultDatasource })),
}));

beforeEach(() => {
  // The picker lists data sources from the async cache
  seedDataSources([defaultDatasource, promDatasource], { legacySrv: 'none' });
});
const runRequestMock = jest.fn().mockReturnValue(
  of<PanelData>({
    state: LoadingState.Done,
    series: [
      toDataFrame({
        fields: [{ name: 'text', type: FieldType.string, values: ['val1', 'val2', 'val11'] }],
      }),
    ],
    timeRange: getDefaultTimeRange(),
  })
);

setRunRequest(runRequestMock);

describe('QueryVariableEditor', () => {
  beforeAll(() => {
    mockBoundingClientRect();
  });

  const onRunQueryMock = jest.fn();

  async function setup(props?: React.ComponentProps<typeof QueryVariableEditor>) {
    const variable = new QueryVariable({
      datasource: {
        uid: defaultDatasource.uid,
        type: defaultDatasource.type,
      },
      query: 'my-query',
      regex: '.*',
      regexApplyTo: 'value',
      sort: VariableSort.alphabeticalAsc,
      refresh: VariableRefresh.onDashboardLoad,
      isMulti: true,
      includeAll: true,
      allValue: 'custom all value',
    });

    return {
      renderer: await act(() => {
        return render(<QueryVariableEditor variable={variable} onRunQuery={onRunQueryMock} {...props} />);
      }),
      variable,
      user: userEvent.setup(),
    };
  }

  afterEach(() => {
    jest.clearAllMocks();
  });

  it('should render the component with initializing the components correctly', async () => {
    const { renderer } = await setup();
    const dataSourcePicker = renderer.getByTestId(selectors.components.DataSourcePicker.inputV2);
    const queryEditor = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsQueryInput
    );
    const regexInput = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsRegExInputV2
    );
    const sortSelect = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsSortSelectV2
    );
    const refreshSelect = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsRefreshSelectV2
    );

    const multiSwitch = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsMultiSwitch
    );
    const includeAllSwitch = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsIncludeAllSwitch
    );
    const allValueInput = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsCustomAllInput
    );

    const allowCustomValueCheckbox = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsAllowCustomValueSwitch
    );

    const staticOptionsToggle = renderer.getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsStaticOptionsToggle
    );

    expect(dataSourcePicker).toBeInTheDocument();
    expect(dataSourcePicker.getAttribute('placeholder')).toBe('Default Test Data Source');
    expect(queryEditor).toBeInTheDocument();
    expect(queryEditor).toHaveValue('my-query');
    expect(regexInput).toBeInTheDocument();
    expect(regexInput).toHaveValue('.*');
    expect(sortSelect).toBeInTheDocument();
    expect(sortSelect).toHaveTextContent('Alphabetical (asc)');
    expect(refreshSelect).toBeInTheDocument();
    expect(getByRole(refreshSelect, 'radio', { name: 'On dashboard load' })).toBeChecked();
    expect(multiSwitch).toBeInTheDocument();
    expect(multiSwitch).toBeChecked();
    expect(allowCustomValueCheckbox).toBeInTheDocument();
    expect(allowCustomValueCheckbox).toBeChecked();
    expect(includeAllSwitch).toBeInTheDocument();
    expect(includeAllSwitch).toBeChecked();
    expect(allValueInput).toBeInTheDocument();
    expect(allValueInput).toHaveValue('custom all value');
    expect(staticOptionsToggle).toBeInTheDocument();
  });

  it('should update the variable with default datasource when opening editor', async () => {
    const onRunQueryMock = jest.fn();
    const variable = new QueryVariable({ datasource: undefined, query: '' });

    await act(() =>
      setup({
        variable,
        onRunQuery: onRunQueryMock,
      })
    );

    await waitFor(async () => {
      expect(variable.state.datasource).not.toBe(undefined);
    });
  });

  it('should update the variable with default query for the selected DS', async () => {
    const onRunQueryMock = jest.fn();
    const variable = new QueryVariable({ datasource: { uid: 'mock-ds-2', type: 'test' }, query: '' });

    const {
      renderer: { getByTestId },
    } = await setup({
      variable,
      onRunQuery: onRunQueryMock,
    });

    const queryInput = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsQueryInput
    );

    await waitFor(async () => {
      expect(onRunQueryMock).toHaveBeenCalledTimes(1);
      expect(queryInput).toHaveValue('default-query');

      await lastValueFrom(variable.validateAndUpdate());
      expect(variable.state.query).toBe('default-query');
    });
  });

  it('should update variable state when changing the datasource', async () => {
    const {
      variable,
      renderer: { getByTestId, getByText },
      user,
    } = await setup();

    expect(variable.state.datasource).toEqual({ uid: 'mock-ds-2', type: 'test' });

    await user.click(getByTestId(selectors.components.DataSourcePicker.inputV2));
    await user.click(getByText(/prom/i));

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.datasource).toEqual({ uid: 'mock-ds-3', type: 'prometheus' });
    expect(variable.state.query).toBe('default-query');
    expect(variable.state.definition).toBe('default-query');
  });

  it('should update the variable state when changing the query', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const queryEditor = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsQueryInput
    );

    await waitFor(async () => {
      await user.type(queryEditor, '-new');
      await user.tab();
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.query).toEqual('my-query-new');
    expect(onRunQueryMock).toHaveBeenCalledTimes(1);
  });

  it('should update the variable state when changing the regex', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const regexInput = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsRegExInputV2
    );

    await waitFor(async () => {
      await user.type(regexInput, '{backspace}?');
      await user.tab();
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.regex).toBe('.?');
  });

  it('should update the variable state when changing the sort', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const sortSelect = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsSortSelectV2
    );

    await waitFor(async () => {
      await user.click(sortSelect);
      const anotherOption = await screen.getByText('Alphabetical (desc)');
      await user.click(anotherOption);
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.sort).toBe(VariableSort.alphabeticalDesc);
  });

  it('should update the variable query definition when changing the query', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const queryEditor = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsQueryInput
    );

    await user.type(queryEditor, '-new');
    await user.tab();

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.definition).toEqual('my-query-new');

    await user.clear(queryEditor);

    await user.type(queryEditor, 'new definition');
    await user.tab();

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.definition).toEqual('new definition');

    await user.clear(queryEditor);
    await user.tab();

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.definition).toEqual('');
  });

  it('should update the variable state when changing the refresh', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const refreshSelect = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsRefreshSelectV2
    );

    await waitFor(async () => {
      await user.click(refreshSelect);
      const anotherOption = await screen.getByText('On time range change');
      await user.click(anotherOption);
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.refresh).toBe(VariableRefresh.onTimeRangeChanged);
  });

  it('should update the variable state when changing the multi switch', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const multiSwitch = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsMultiSwitch
    );

    await waitFor(async () => {
      await user.click(multiSwitch);
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.isMulti).toBe(false);
  });

  it('should update the variable state when changing the include all switch', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const includeAllSwitch = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsIncludeAllSwitch
    );

    await waitFor(async () => {
      await user.click(includeAllSwitch);
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.includeAll).toBe(false);
  });

  it('should update the variable state when changing the all value', async () => {
    const {
      variable,
      renderer: { getByTestId },
      user,
    } = await setup();
    const allValueInput = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.General.selectionOptionsCustomAllInput
    );

    await waitFor(async () => {
      await user.type(allValueInput, ' and another value');
      await user.tab();
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.allValue).toBe('custom all value and another value');
  });

  it('should update the variable state when adding two static options', async () => {
    const {
      variable,
      renderer: { getByTestId, getAllByPlaceholderText },
      user,
    } = await setup();

    // Initially no static options
    expect(variable.state.staticOptions).toBeUndefined();

    // First enable static options
    const staticOptionsToggle = getByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsStaticOptionsToggle
    );
    await userEvent.click(staticOptionsToggle);

    // Add first static option
    const addButton = getByTestId(selectors.pages.Dashboard.Settings.Variables.Edit.StaticOptionsEditor.addButton);
    await user.click(addButton);

    // Enter label and value for first option
    await user.type(getAllByPlaceholderText('text')[0], 'First Option[Tab]');
    await user.type(getAllByPlaceholderText('value')[0], 'first-value[Tab]');
    await screen.findByDisplayValue('first-value');

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.staticOptions).toEqual([
      { label: 'First Option', value: 'first-value', properties: { text: 'First Option', value: 'first-value' } },
    ]);

    // Add second static option
    await user.click(addButton);

    // Enter label and value for second option
    await user.type(getAllByPlaceholderText('text')[1], 'Second Option[Tab]');
    await user.type(getAllByPlaceholderText('value')[1], 'second-value[Tab]');
    await screen.findByDisplayValue('second-value');

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.staticOptions).toEqual([
      { label: 'First Option', value: 'first-value', properties: { text: 'First Option', value: 'first-value' } },
      { label: 'Second Option', value: 'second-value', properties: { text: 'Second Option', value: 'second-value' } },
    ]);
  });

  it('should return an empty array if variable is not a QueryVariable', () => {
    const consoleWarnSpy = jest.spyOn(console, 'warn').mockImplementation(() => {});
    const variable = new TextBoxVariable({ name: 'test', value: 'test value' });
    const result = getQueryVariableOptions(variable);
    expect(result).toEqual([]);
    expect(consoleWarnSpy).toHaveBeenCalledWith('getQueryVariableOptions: variable is not a QueryVariable');
    consoleWarnSpy.mockRestore();
  });

  it('when a query is previewed and discarded in the modal, the variable is unchanged', async () => {
    const variable = new QueryVariable({
      name: 'test',
      datasource: { uid: defaultDatasource.uid, type: defaultDatasource.type },
      query: 'initial query',
    });
    const [descriptor] = getQueryVariableOptions(variable);
    descriptor.parent = new OptionsPaneCategoryDescriptor({
      id: 'query-options',
      title: 'Query options',
    });
    const user = userEvent.setup();
    render(descriptor.renderElement());

    await user.click(screen.getByRole('button', { name: 'Open variable editor' }));
    const modal = await screen.findByRole('dialog', { name: 'Query variable: test' });
    const queryInput = await within(modal).findByTestId(
      selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsQueryInput
    );
    await user.clear(queryInput);
    await user.type(queryInput, 'updated query');
    await user.tab();
    await user.click(within(modal).getByRole('button', { name: 'Run query' }));

    expect(await within(modal).findByText('Preview of values (3)')).toBeInTheDocument();
    expect(within(modal).getByText('val1')).toBeInTheDocument();
    expect(within(modal).getByText('val2')).toBeInTheDocument();
    expect(within(modal).getByText('val11')).toBeInTheDocument();
    expect(queryInput).toHaveValue('updated query');
    expect(variable.state.query).toBe('initial query');
    expect(variable.state.options).toEqual([]);
    expect(within(modal).queryByRole('radio', { name: /on dashboard load/i })).not.toBeInTheDocument();

    await user.click(within(modal).getByRole('button', { name: 'Discard' }));

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(variable.state.query).toBe('initial query');
    expect(variable.state.options).toEqual([]);

    await user.click(screen.getByRole('button', { name: 'Open variable editor' }));
    const reopenedModal = await screen.findByRole('dialog', { name: 'Query variable: test' });
    expect(
      await within(reopenedModal).findByTestId(
        selectors.pages.Dashboard.Settings.Variables.Edit.QueryVariable.queryOptionsQueryInput
      )
    ).toHaveValue('initial query');
  });
});

describe('Editor', () => {
  const variable = new QueryVariable({
    datasource: {
      uid: defaultDatasource.uid,
      type: defaultDatasource.type,
    },
    query: '',
    regex: '.*',
  });

  it('should update variable state when datasource is changed', async () => {
    await act(async () => {
      render(<Editor variable={variable} />);
    });

    const dataSourcePicker = screen.getByLabelText('Target data source');
    expect(dataSourcePicker).toBeInTheDocument();

    const user = userEvent.setup();
    await user.click(dataSourcePicker);
    await user.click(screen.getByText(/prom/i));

    await waitFor(async () => {
      await lastValueFrom(variable.validateAndUpdate());
    });

    expect(variable.state.datasource).toEqual({ uid: 'mock-ds-3', type: 'prometheus' });
  });

  it.each([
    { scope: 'concrete', uid: promDatasource.uid, label: promDatasource.name, editor: 'sidebar' },
    { scope: 'row-scoped', uid: '${AZ_PROMETHEUS}', label: '${AZ_PROMETHEUS}', editor: 'sidebar' },
    { scope: 'row-scoped draft', uid: '${AZ_PROMETHEUS}', label: '${AZ_PROMETHEUS}', editor: 'draft' },
    { scope: 'row-scoped settings', uid: '${AZ_PROMETHEUS}', label: '${AZ_PROMETHEUS}', editor: 'settings' },
  ])(
    'retains the $scope Prometheus datasource and query after opening and dismissing the picker',
    async ({ uid, label, editor }) => {
      const datasourceRef = { uid, type: 'prometheus' };
      const query = 'label_values(cluster)';
      const datasourceVariable = new DataSourceVariable({
        name: 'AZ_PROMETHEUS',
        pluginId: 'prometheus',
        value: promDatasource.uid,
        text: promDatasource.name,
        isMulti: false,
        includeAll: false,
      });
      const queryVariable = new QueryVariable({ name: 'Cluster', datasource: datasourceRef, query, definition: query });
      const row = new RowItem({
        title: 'Row',
        $variables: new SceneVariableSet({ variables: [datasourceVariable, queryVariable] }),
        layout: AutoGridLayoutManager.createEmpty(),
      });
      // Parent links provide scope without activating the dashboard and running variable queries.
      const dashboard = new DashboardScene({
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
        body: new RowsLayoutManager({ rows: [row] }),
      });
      const editedVariable =
        editor === 'draft'
          ? renderHook(() => useDraftVariable(queryVariable)).result.current.draftVariable
          : queryVariable;
      const rowScope = { __sceneObject: new SafeSerializableSceneObject(editedVariable) };
      const variableRef = { uid: '${AZ_PROMETHEUS}', type: 'prometheus' };

      const resolveSettings = (ref?: DataSourceRef | string | null, scopedVars?: ScopedVars) => {
        const uid = typeof ref === 'string' ? ref : ref?.uid;
        if (!uid) {
          return undefined;
        }

        const context = scopedVars?.__sceneObject?.value.valueOf() ?? dashboard;
        const resolvedUid = sceneGraph.interpolate(context, uid, scopedVars);
        if (resolvedUid !== promDatasource.uid) {
          return undefined;
        }

        return uid === resolvedUid
          ? promDatasource
          : { ...promDatasource, uid, name: uid, isDefault: false, rawRef: { uid: resolvedUid, type: 'prometheus' } };
      };

      expect(resolveSettings(variableRef)).toBeUndefined();
      expect(resolveSettings(variableRef, rowScope)?.rawRef?.uid).toBe(promDatasource.uid);

      function PrometheusQueryEditor({ query, datasource }: VariableQueryEditorProps) {
        return <input aria-label={`${datasource.type} variable query`} value={query} readOnly />;
      }

      const datasource: DataSourceApi = {
        ...promDatasource,
        query: jest.fn(),
        testDatasource: jest.fn(),
        getRef: () => ({ uid: promDatasource.uid, type: 'prometheus' }),
        variables: {
          getType: () => VariableSupportType.Custom,
          query: jest.fn(),
          editor: jest.fn().mockImplementation(PrometheusQueryEditor),
        },
      };
      const serviceMock = jest.mocked(getDataSourceSrv);
      const instanceMock = jest.mocked(getDataSourceInstance);
      const originalService = serviceMock.getMockImplementation()!;
      const originalInstance = instanceMock.getMockImplementation()!;
      serviceMock.mockReturnValue({
        ...getDataSourceSrv(),
        getInstanceSettings: resolveSettings,
        getList: () => [promDatasource, resolveSettings(variableRef, rowScope)!],
      });
      instanceMock.mockImplementation(async (ref, scopedVars) => {
        if (!resolveSettings(ref, scopedVars)) {
          throw new Error(`Datasource ${typeof ref === 'string' ? ref : ref?.uid} was not found`);
        }
        return datasource;
      });

      try {
        const user = userEvent.setup();
        await act(async () =>
          render(
            editor === 'settings' ? (
              <QueryVariableEditor variable={editedVariable} onRunQuery={jest.fn()} />
            ) : (
              <Editor variable={editedVariable} />
            )
          )
        );

        const picker = screen.getByLabelText(editor === 'settings' ? 'Data source' : 'Target data source');
        await user.click(picker);
        expect(picker).toHaveAttribute('aria-expanded', 'true');
        await user.keyboard('{Escape}');
        expect(picker).toHaveAttribute('aria-expanded', 'false');

        expect(queryVariable.state.datasource).toEqual(datasourceRef);
        expect(queryVariable.state.query).toBe(query);
        expect(queryVariable.state.definition).toBe(query);
        expect(editedVariable.state).toMatchObject({ datasource: datasourceRef, query, definition: query });
        await waitFor(() => {
          expect({
            datasource: picker.getAttribute('placeholder'),
            query: screen.queryByRole('textbox', { name: 'prometheus variable query' })?.getAttribute('value'),
          }).toEqual({ datasource: label, query });
        });

        const datasourceLoads = instanceMock.mock.calls.length;
        act(() => editedVariable.setState({ regex: 'cluster.*' }));
        expect(instanceMock).toHaveBeenCalledTimes(datasourceLoads);
      } finally {
        serviceMock.mockImplementation(originalService);
        instanceMock.mockImplementation(originalInstance);
      }
    }
  );
});
