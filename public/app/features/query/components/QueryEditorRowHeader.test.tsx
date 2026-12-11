import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { seedDataSources } from 'test/helpers/seedDataSources';

import { type DataSourceInstanceSettings } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { getTemplateSrv, setTemplateSrv, type TemplateSrv } from '@grafana/runtime';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { mockDataSource } from 'app/features/alerting/unified/testSetup/mockDataSource';
import { DataSourceType } from 'app/features/alerting/unified/utils/datasource';

import { type Props, QueryEditorRowHeader } from './QueryEditorRowHeader';

const mockDS = mockDataSource(
  {
    name: 'CloudManager',
    type: DataSourceType.Alertmanager,
  },
  // The data source list only holds plugins with at least one capability
  { metrics: true }
);

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceSrv: () => ({
    get: () => Promise.resolve(mockDS),
    getInstanceSettings: () => mockDS,
  }),
}));

describe('QueryEditorRowHeader', () => {
  const originalTemplateSrv = getTemplateSrv();

  beforeAll(() => {
    mockBoundingClientRect();
  });

  beforeEach(() => {
    // The picker lists data sources from the async cache, and lists data source variables from the template service
    seedDataSources([mockDS], { legacySrv: 'none' });
    setTemplateSrv({
      getVariables: () => [
        { id: 'dsVariable', name: 'dsVariable', type: 'datasource', current: { value: mockDS.uid } },
      ],
    } as unknown as TemplateSrv);
  });

  afterEach(() => {
    setTemplateSrv(originalTemplateSrv);
  });

  it('Can edit title', async () => {
    const scenario = renderScenario({});
    await userEvent.click(screen.getByTestId(selectors.components.QueryEditorRow.title('A')));

    const input = screen.getByTestId('query-name-input');
    await userEvent.clear(input);
    await userEvent.type(input, 'new name');

    // blur the field
    await userEvent.click(document.body);

    expect(jest.mocked(scenario.props.onChange).mock.calls[0][0].refId).toBe('new name');
  });

  it('Show error when other query with same name exists', async () => {
    renderScenario({});

    await userEvent.click(screen.getByTestId(selectors.components.QueryEditorRow.title('A')));
    const input = screen.getByTestId('query-name-input');
    await userEvent.clear(input);
    await userEvent.type(input, 'B');
    const alert = await screen.findByRole('alert');

    expect(alert.textContent).toBe('Query name already exists');
  });

  it('Show error when empty name is specified', async () => {
    renderScenario({});

    await userEvent.click(screen.getByTestId(selectors.components.QueryEditorRow.title('A')));
    const input = screen.getByTestId('query-name-input');
    await userEvent.clear(input);
    const alert = await screen.findByRole('alert');

    expect(alert.textContent).toBe('An empty query name is not allowed');
  });

  it('should show data source picker when callback is passed', async () => {
    renderScenario({ onChangeDataSource: () => {} });
    // Let the picker's async data source list load, so its state update lands inside the test
    await act(async () => {});

    expect(screen.queryByTestId(selectors.components.DataSourcePicker.container)).not.toBeNull();
  });

  it('should not show data source picker when no callback is passed', async () => {
    renderScenario({ onChangeDataSource: undefined });

    expect(screen.queryByTestId(selectors.components.DataSourcePicker.container)).toBeNull();
  });

  it('should render variables in the data source picker', async () => {
    renderScenario({ onChangeDataSource: () => {} });

    const dsSelect = screen.getByTestId(selectors.components.DataSourcePicker.container).querySelector('input')!;
    await userEvent.click(dsSelect);
    expect(await screen.findByText('${dsVariable}')).toBeInTheDocument();
  });
});

function renderScenario(overrides: Partial<Props>) {
  const props: Props = {
    query: {
      refId: 'A',
    },
    queries: [
      {
        refId: 'A',
      },
      {
        refId: 'B',
      },
    ],
    dataSource: {} as DataSourceInstanceSettings,
    hidden: false,
    onChange: jest.fn(),
    collapsedText: '',
  };

  Object.assign(props, overrides);

  return {
    props,
    renderResult: render(<QueryEditorRowHeader {...props} />),
  };
}
