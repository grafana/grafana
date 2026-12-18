import { act, render, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { of } from 'rxjs';

import {
  type AnnotationQuery,
  FieldType,
  LoadingState,
  type PanelData,
  VariableSupportType,
  getDefaultTimeRange,
  toDataFrame,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { setRunRequest } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';
import { mockDataSource } from 'app/features/alerting/unified/testSetup/mockDataSource';
import { LegacyVariableQueryEditor } from 'app/features/variables/editor/LegacyVariableQueryEditor';

import { AnnotationSettingsEdit } from './AnnotationSettingsEdit';

const defaultDatasource = mockDataSource({
  name: 'Default Test Data Source',
  type: 'test',
});

const promDatasource = mockDataSource({
  name: 'Prometheus',
  type: 'prometheus',
});

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: () => ({
    get: async () => ({
      ...defaultDatasource,
      variables: {
        getType: () => VariableSupportType.Custom,
        query: jest.fn(),
        editor: jest.fn().mockImplementation(LegacyVariableQueryEditor),
      },
    }),
    getList: () => [defaultDatasource, promDatasource],
    getInstanceSettings: () => ({ ...defaultDatasource }),
  }),
  getDataSourceInstance: jest.fn(async () => ({
    ...defaultDatasource,
    variables: {
      getType: () => VariableSupportType.Custom,
      query: jest.fn(),
      editor: jest.fn().mockImplementation(LegacyVariableQueryEditor),
    },
  })),
  getDataSourceInstanceSettings: jest.fn(async () => ({ ...defaultDatasource })),
  useDataSourceInstanceList: () => ({ isLoading: false, items: [defaultDatasource, promDatasource] }),
}));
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

describe('AnnotationSettingsEdit', () => {
  const mockOnUpdate = jest.fn();
  const mockGoBackToList = jest.fn();
  const mockOnDelete = jest.fn();

  async function setup(overrides?: Partial<AnnotationQuery>) {
    const annotationQuery: AnnotationQuery = {
      name: 'test',
      datasource: defaultDatasource,
      enable: true,
      hide: false,
      iconColor: 'blue',
      ...overrides,
    };

    const props = {
      annotation: annotationQuery,
      onUpdate: mockOnUpdate,
      editIndex: 1,
      panels: [],
      onBackToList: mockGoBackToList,
      onDelete: mockOnDelete,
    };

    return {
      anno: annotationQuery,
      renderer: await act(async () => render(<AnnotationSettingsEdit {...props} />)),
      user: userEvent.setup(),
    };
  }

  beforeAll(() => {
    // For testing combobox
    mockComboboxRect();
  });

  afterEach(() => {
    jest.clearAllMocks();
  });

  it('should render', async () => {
    const {
      renderer: { getByTestId },
    } = await setup();

    const nameInput = getByTestId(selectors.pages.Dashboard.Settings.Annotations.Settings.name);
    const dataSourceSelect = getByTestId(selectors.components.DataSourcePicker.container);
    const enableToggle = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.enable);
    const annotationControlsDisplaySelect = getByTestId(
      selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.annotationControlsDisplay
    );
    const iconColorToggle = getByTestId(selectors.components.ColorSwatch.name);
    const panelSelect = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.showInLabel);
    const deleteAnno = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.delete);
    const apply = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.apply);

    expect(nameInput).toBeInTheDocument();
    expect(dataSourceSelect).toBeInTheDocument();
    expect(enableToggle).toBeInTheDocument();
    expect(annotationControlsDisplaySelect).toBeInTheDocument();
    expect(iconColorToggle).toBeInTheDocument();
    expect(panelSelect).toBeInTheDocument();
    expect(deleteAnno).toBeInTheDocument();
    expect(apply).toBeInTheDocument();
  });

  it('should update annotation name on change', async () => {
    const {
      renderer: { getByTestId },
      user,
    } = await setup();

    await user.type(getByTestId(selectors.pages.Dashboard.Settings.Annotations.Settings.name), 'new name');

    expect(mockOnUpdate).toHaveBeenCalled();
  });

  it('should update the annotation description on change', async () => {
    const {
      renderer: { getByRole },
      user,
    } = await setup();

    await user.type(getByRole('textbox', { name: /^Description/ }), 'D');

    expect(mockOnUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ name: 'test', description: 'D' }), 1);
  });

  it('should remove the annotation description when it is cleared', async () => {
    const {
      renderer: { getByRole },
      user,
    } = await setup({ description: 'D' });

    await user.clear(getByRole('textbox', { name: /^Description/ }));

    expect(mockOnUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ name: 'test' }), 1);
    expect(mockOnUpdate.mock.lastCall[0].description).toBeUndefined();
  });

  it('should keep the description when changing to a data source of another type', async () => {
    const {
      renderer: { getByTestId, findByText },
      user,
    } = await setup({ description: 'Production deploys' });

    await user.click(getByTestId(selectors.components.DataSourcePicker.inputV2));
    await user.click(await findByText('Prometheus'));

    expect(mockOnUpdate).toHaveBeenCalledWith(
      expect.objectContaining({
        datasource: expect.objectContaining({ type: 'prometheus' }),
        description: 'Production deploys',
      }),
      1
    );
  });

  it('should toggle annotation enabled on change', async () => {
    const {
      renderer: { getByTestId },
      user,
      anno,
    } = await setup();

    const annoArg = {
      ...anno,
      enable: !anno.enable,
    };

    const enableToggle = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.enable);

    await user.click(enableToggle);

    expect(mockOnUpdate).toHaveBeenCalledTimes(1);
    expect(mockOnUpdate).toHaveBeenCalledWith(annoArg, 1);
  });

  it('should set annotation filter', async () => {
    const {
      renderer: { getByTestId },
      user,
    } = await setup();

    const panelSelect = getByTestId(selectors.components.Annotations.annotationsTypeInput);

    await user.click(panelSelect);
    await user.tab();

    expect(mockOnUpdate).toHaveBeenCalledTimes(1);
    expect(mockOnUpdate).toHaveBeenCalledWith(expect.objectContaining({ filter: undefined }), 1);
  });

  it('should delete annotation', async () => {
    const {
      renderer: { getByTestId },
      user,
    } = await setup();

    const deleteAnno = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.delete);

    await user.click(deleteAnno);

    expect(mockOnDelete).toHaveBeenCalledTimes(1);
  });

  it('should go back to list annotation', async () => {
    const {
      renderer: { getByTestId },
      user,
    } = await setup();

    const goBack = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.apply);

    await user.click(goBack);

    expect(mockGoBackToList).toHaveBeenCalledTimes(1);
  });

  it('should render the annotation controls display combobox', async () => {
    const {
      renderer: { getByTestId },
    } = await setup();

    const field = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.annotationControlsDisplay);
    const combobox = within(field).getByRole('combobox');
    expect(combobox).toBeInTheDocument();
    expect(combobox).toHaveValue('Above dashboard');
  });

  it('should set placement to undefined when selecting "Above dashboard" instead of  "Controls menu"', async () => {
    const annotationQuery: AnnotationQuery = {
      name: 'test',
      datasource: defaultDatasource,
      enable: true,
      hide: false,
      iconColor: 'blue',
      placement: 'inControlsMenu',
    };

    const props = {
      annotation: annotationQuery,
      onUpdate: mockOnUpdate,
      editIndex: 1,
      panels: [],
      onBackToList: mockGoBackToList,
      onDelete: mockOnDelete,
    };

    const {
      user,
      renderer: { getByTestId, findByText },
    } = {
      user: userEvent.setup(),
      renderer: await act(async () => render(<AnnotationSettingsEdit {...props} />)),
    };

    const field = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.annotationControlsDisplay);
    const combobox = within(field).getByRole('combobox');
    await user.click(combobox);

    const aboveDashboardOption = await findByText('Above dashboard');
    await user.click(aboveDashboardOption);

    expect(mockOnUpdate).toHaveBeenCalledTimes(1);
    expect(mockOnUpdate).toHaveBeenCalledWith(
      {
        ...annotationQuery,
        placement: undefined,
      },
      1
    );
  });

  it('should set `hide: true` and `placement: undefined` when selecting "Hidden"', async () => {
    const annotationQuery: AnnotationQuery = {
      name: 'test',
      datasource: defaultDatasource,
      enable: true,
      hide: false,
      iconColor: 'blue',
      placement: 'inControlsMenu',
    };

    const props = {
      annotation: annotationQuery,
      onUpdate: mockOnUpdate,
      editIndex: 1,
      panels: [],
      onBackToList: mockGoBackToList,
      onDelete: mockOnDelete,
    };

    const {
      user,
      renderer: { getByTestId, findByText },
    } = {
      user: userEvent.setup(),
      renderer: await act(async () => render(<AnnotationSettingsEdit {...props} />)),
    };

    const field = getByTestId(selectors.pages.Dashboard.Settings.Annotations.NewAnnotation.annotationControlsDisplay);
    const combobox = within(field).getByRole('combobox');
    await user.click(combobox);

    const hiddenOption = await findByText('Hidden');
    await user.click(hiddenOption);

    expect(mockOnUpdate).toHaveBeenCalledTimes(1);
    expect(mockOnUpdate).toHaveBeenCalledWith(
      {
        ...annotationQuery,
        hide: true,
        placement: undefined,
      },
      1
    );
  });
});
