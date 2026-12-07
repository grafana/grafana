import { CompletionContext } from '@codemirror/autocomplete';
import { MySQL, sql as sqlLanguage } from '@codemirror/lang-sql';
import { EditorState } from '@codemirror/state';
import { act, render, testWithFeatureToggles, userEvent, waitFor } from 'test/test-utils';

import { type AdHocVariableFilter, type DataFrame, type DataQueryRequest, type ScopedVars } from '@grafana/data';
import { SQLEditor } from '@grafana/plugin-ui';
import { reportInteraction } from '@grafana/runtime';
import { type DataQuery } from '@grafana/schema';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { dataSource } from '../../ExpressionDatasource';
import { type ExpressionQuery, ExpressionQueryType } from '../../types';
import { ALLOWED_FUNCTIONS, fetchSQLFields } from '../../utils/metaSqlExpr';

import { SqlEditor } from './SqlEditor/SqlEditor';
import { getSqlCompletionSource } from './SqlEditor/utils';
import { SqlExpr, type SqlExprProps } from './SqlExpr';
import { SqlQueryActions } from './SqlQueryActions';

function mockMetadata(request: Partial<DataQueryRequest<ExpressionQuery>>): SqlExprProps['metadata'] {
  return {
    data: {
      series: [],
      request,
    },
  } as unknown as SqlExprProps['metadata'];
}

jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  useStyles2: jest.fn().mockImplementation(() => ({})),
}));

jest.mock('@grafana/plugin-ui', () => ({
  QueryFormat: {
    Table: 'table',
  },
  CompletionItemKind: {
    Field: 'Field',
  },
  SQLEditor: jest.fn(({ query, onChange, children }) => (
    <div>
      <div data-testid="legacy-sql-editor">{query}</div>
      <button onClick={() => onChange('')}>Clear SQL</button>
      {children?.({ formatQuery: jest.fn() })}
    </div>
  )),
}));

jest.mock('react-virtualized-auto-sizer', () => ({
  __esModule: true,
  default: ({ children }: { children: (size: { width: number; height: number }) => unknown }) =>
    children({ width: 800, height: 300 }),
}));

jest.mock('./SqlEditor/SqlEditor', () => ({
  SqlEditor: jest.fn(({ value, onChange, children }) => (
    <div>
      <div data-testid="sql-editor">{value}</div>
      <button onClick={() => onChange('')}>Clear SQL</button>
      {children?.({ formatQuery: jest.fn() })}
    </div>
  )),
}));

jest.mock('./SqlQueryActions', () => ({
  SqlQueryActions: jest.fn(() => null),
}));

// The lazy signature-metadata load is covered by its own hook test; stub it here
// so the async import doesn't schedule state updates outside act().
jest.mock('./hooks/useFunctionSignatures', () => ({
  useFunctionSignatures: jest.fn(() => undefined),
}));

const mockBackendSrv = {
  post: jest.fn().mockResolvedValue({
    kind: 'SQLSchemaResponse',
    apiVersion: 'query.grafana.app/v0alpha1',
    sqlSchemas: {},
  }),
};

const mockDataSourceSrv = {
  get: jest.fn().mockResolvedValue({
    getRef: () => ({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
  }),
  getInstanceSettings: jest.fn().mockReturnValue({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
};

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: () => mockBackendSrv,
  getDataSourceSrv: () => mockDataSourceSrv,
  reportInteraction: jest.fn(),
  getDataSourceInstance: (ref: unknown) => mockDataSourceSrv.get(ref),
  getDataSourceInstanceSettings: jest.fn().mockResolvedValue({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
}));
describe('SqlExpr', () => {
  const SqlEditorMock = jest.mocked(SqlEditor);
  const SQLEditorMock = jest.mocked(SQLEditor);
  const SqlQueryActionsMock = jest.mocked(SqlQueryActions);

  beforeEach(() => {
    SqlEditorMock.mockClear();
    SQLEditorMock.mockClear();
    SqlQueryActionsMock.mockClear();
    jest.mocked(reportInteraction).mockClear();
  });

  afterEach(async () => {
    // Reset flag state so the editor selection can't leak between tests. Wrap in act()
    // because setTestFlags fires OpenFeature events that re-render the still-mounted
    // component (RTL cleanup runs in a later afterEach).
    await act(async () => {
      setTestFlags({});
    });
  });

  it('initializes new expressions with default query', async () => {
    const onChange = jest.fn();
    const refIds = [{ value: 'A' }];
    const query = { refId: 'expr1', type: 'sql', expression: '' } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />);

    await waitFor(() => {
      expect(onChange).toHaveBeenCalled();
    });

    const updatedQuery = onChange.mock.calls[0][0];
    expect(updatedQuery.expression.toUpperCase()).toContain('SELECT');
  });

  it('uses a placeholder table when initializing without refIds', async () => {
    const onChange = jest.fn();
    const query = { refId: 'expr1', type: 'sql', expression: '' } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={[]} query={query} queries={[]} />);

    await waitFor(() => expect(onChange).toHaveBeenCalled());
    expect(onChange.mock.calls[0][0].expression).toContain('FROM\n  `table name`');
  });

  it('preserves existing expressions when mounted', async () => {
    const onChange = jest.fn();
    const refIds = [{ value: 'A' }];
    const existingExpression = 'SELECT 1 AS foo';
    const query = { refId: 'expr1', type: 'sql', expression: existingExpression } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />);

    await waitFor(() => {
      expect(query.expression).toBe(existingExpression);
    });
  });

  it('uses the legacy SQL editor when sqlExpressionsCodeMirror is disabled', async () => {
    const onChange = jest.fn();
    const refIds = [{ value: 'A' }];
    const query = { refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery;

    const { findByTestId } = render(<SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />);

    expect(await findByTestId('legacy-sql-editor')).toHaveTextContent('SELECT * FROM A');
    expect(SQLEditorMock.mock.calls[0][0]).toEqual(
      expect.objectContaining({
        language: expect.objectContaining({
          completionProvider: expect.any(Function),
        }),
      })
    );
    expect(SqlEditorMock).not.toHaveBeenCalled();
  });

  it('quotes legacy editor table completions that contain spaces', async () => {
    render(
      <SqlExpr
        onChange={jest.fn()}
        refIds={[{ value: 'table A' }]}
        query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM `table A`' } as ExpressionQuery}
        queries={[]}
      />
    );

    const getCompletionProvider = SQLEditorMock.mock.calls[0][0].language?.completionProvider;
    if (!getCompletionProvider) {
      throw new Error('Expected legacy completion provider');
    }

    const monaco = {} as Parameters<typeof getCompletionProvider>[0];
    const sqlLanguage = {} as Parameters<typeof getCompletionProvider>[1];
    const completionProvider = getCompletionProvider(monaco, sqlLanguage);
    const resolveTables = completionProvider.tables?.resolve;
    if (!resolveTables) {
      throw new Error('Expected legacy table completion resolver');
    }

    await expect(resolveTables(null)).resolves.toEqual([{ name: 'table A', completion: '`table A`' }]);
  });

  it('uses the CodeMirror SQL editor when sqlExpressionsCodeMirror is enabled', () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onChange = jest.fn();
    const refIds = [{ value: 'A' }];
    const query = { refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />);

    expect(SqlEditorMock.mock.calls[0][0]).toEqual(
      expect.objectContaining({
        value: 'SELECT * FROM A',
        completionProvider: expect.any(Object),
      })
    );
    expect(SQLEditorMock).not.toHaveBeenCalled();
  });

  it('allows clearing an existing expression without restoring the default query', async () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onChange = jest.fn();
    const refIds = [{ value: 'A' }];
    const existingExpression = 'SELECT 1 AS foo';
    const query = { refId: 'expr1', type: 'sql', expression: existingExpression } as ExpressionQuery;
    const { findByTestId, getByRole, rerender } = render(
      <SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />
    );

    expect(await findByTestId('sql-editor')).toHaveTextContent(existingExpression);

    await userEvent.click(getByRole('button', { name: 'Clear SQL' }));

    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ expression: '' }));

    rerender(<SqlExpr onChange={onChange} refIds={refIds} query={{ ...query, expression: '' }} queries={[]} />);

    expect(await findByTestId('sql-editor')).toBeEmptyDOMElement();
  });

  it('adds alerting format when alerting prop is true', async () => {
    const onChange = jest.fn();
    const refIds = [{ value: 'A' }];
    const query = { refId: 'expr1', type: 'sql' } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={refIds} query={query} alerting queries={[]} />);

    await waitFor(() => {
      const updatedQuery = onChange.mock.calls[0][0];
      expect(updatedQuery.format).toBe('alerting');
    });
  });

  it('passes SQL completions to the editor', () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onChange = jest.fn();
    const refIds = [{ label: 'Query A', value: 'A' }];
    const query = { refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />);

    expect(SqlEditorMock.mock.calls[0][0]).toEqual(
      expect.objectContaining({
        ariaLabel: 'SQL expression editor',
        completionProvider: expect.any(Object),
      })
    );

    // Assert against the latest render: a prior test's component can emit a late re-render
    // (see the afterEach note on lingering components) that would otherwise land as calls[0].
    expect(SqlEditorMock.mock.lastCall?.[0].completionProvider?.tables?.()).toEqual([
      expect.objectContaining({ label: 'Query A', insertText: 'A' }),
    ]);
  });

  it('quotes refId names with spaces in the seeded query and table completions', async () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onChange = jest.fn();
    const refIds = [{ label: 'table A', value: 'table A' }];
    const query = { refId: 'expr1', type: 'sql', expression: '' } as ExpressionQuery;

    render(<SqlExpr onChange={onChange} refIds={refIds} query={query} queries={[]} />);

    // Read the editor props synchronously, before the await below can let a late re-render
    // (see the afterEach note on lingering components) land as a newer mock call.
    expect(SqlEditorMock.mock.lastCall?.[0].completionProvider?.tables?.()).toEqual([
      expect.objectContaining({ label: 'table A', insertText: '`table A`' }),
    ]);

    await waitFor(() => expect(onChange).toHaveBeenCalled());
    expect(onChange.mock.calls[0][0].expression).toContain('`table A`');
  });

  describe('autocomplete metadata', () => {
    afterEach(() => {
      jest.restoreAllMocks();
      mockDataSourceSrv.get.mockResolvedValue({
        getRef: () => ({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
      });
    });

    it('uses interpolated source queries for column autocomplete', async () => {
      setTestFlags({ sqlExpressionsCodeMirror: true, sqlExpressionsColumnAutoComplete: true });

      const onChange = jest.fn();
      const sourceQuery = {
        refId: 'A',
        datasource: { uid: 'prometheus-uid', type: 'prometheus' },
        expr: 'up{job="$job"}',
      };
      const interpolatedQuery = {
        ...sourceQuery,
        expr: 'up{job="api"}',
      };
      const scopedVars: ScopedVars = {
        job: { text: 'api', value: 'api' },
      };
      const filters: AdHocVariableFilter[] = [{ key: 'cluster', operator: '=', value: 'prod' }];
      const interpolateVariablesInQueries = jest.fn().mockReturnValue([interpolatedQuery]);
      const runMetaSQLExprQuery = jest
        .spyOn(dataSource, 'runMetaSQLExprQuery')
        .mockResolvedValue({ fields: [], length: 0 } as DataFrame);

      mockDataSourceSrv.get.mockResolvedValueOnce({ interpolateVariablesInQueries });

      render(
        <SqlExpr
          onChange={onChange}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[sourceQuery]}
          metadata={mockMetadata({ scopedVars, filters })}
        />
      );

      const completionProvider = SqlEditorMock.mock.calls[0][0].completionProvider;
      if (!completionProvider?.columns) {
        throw new Error('Expected columns completion provider');
      }

      await completionProvider.columns({ table: 'A' });

      expect(interpolateVariablesInQueries).toHaveBeenCalledWith([sourceQuery], scopedVars, filters);
      expect(runMetaSQLExprQuery.mock.calls[0][2]).toEqual([interpolatedQuery]);
    });
  });

  it('returns no column completions when the column autocomplete toggle is disabled', async () => {
    // sqlExpressionsColumnAutoComplete stays disabled here, so the provider should short-circuit
    // without ever fetching fields, even though a fetch would succeed.
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery').mockResolvedValue({
      fields: [{ name: 'cpu', type: 'number', config: {}, values: [] }],
      length: 1,
    } as unknown as DataFrame);

    render(
      <SqlExpr
        onChange={jest.fn()}
        refIds={[{ value: 'A' }]}
        query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
        queries={[{ refId: 'A' }]}
      />
    );

    const completionProvider = SqlEditorMock.mock.calls[0][0].completionProvider;
    if (!completionProvider?.columns) {
      throw new Error('Expected columns completion provider');
    }

    await expect(completionProvider.columns({ table: 'A' })).resolves.toEqual([]);
    expect(runMetaSQLExprQuery).not.toHaveBeenCalled();

    runMetaSQLExprQuery.mockRestore();
  });

  describe('autocomplete completions', () => {
    afterEach(() => {
      jest.restoreAllMocks();
      mockDataSourceSrv.get.mockResolvedValue({
        getRef: () => ({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
      });
    });

    it('returns no column completions when the field fetch fails', async () => {
      setTestFlags({ sqlExpressionsCodeMirror: true, sqlExpressionsColumnAutoComplete: true });

      jest.spyOn(dataSource, 'runMetaSQLExprQuery').mockRejectedValue(new Error('boom'));

      render(
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[{ refId: 'A' }]}
        />
      );

      const completionProvider = SqlEditorMock.mock.calls[0][0].completionProvider;
      if (!completionProvider?.columns) {
        throw new Error('Expected columns completion provider');
      }

      await expect(completionProvider.columns({ table: 'A' })).resolves.toEqual([]);
    });

    it('maps fetched fields to column completions', async () => {
      setTestFlags({ sqlExpressionsCodeMirror: true, sqlExpressionsColumnAutoComplete: true });

      jest.spyOn(dataSource, 'runMetaSQLExprQuery').mockResolvedValue({
        fields: [{ name: 'cpu', type: 'number', config: {}, values: [] }],
        length: 1,
      } as unknown as DataFrame);

      render(
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[{ refId: 'A' }]}
        />
      );

      const completionProvider = SqlEditorMock.mock.calls[0][0].completionProvider;
      if (!completionProvider?.columns) {
        throw new Error('Expected columns completion provider');
      }

      await expect(completionProvider.columns({ table: 'A' })).resolves.toEqual([
        { label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 },
      ]);
    });

    it('maps fetched fields to column completions for table names with spaces', async () => {
      setTestFlags({ sqlExpressionsCodeMirror: true, sqlExpressionsColumnAutoComplete: true });

      const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery').mockResolvedValue({
        fields: [
          { name: 'time', type: 'time', config: {}, values: [] },
          { name: '__value__', type: 'number', config: {}, values: [] },
        ],
        length: 1,
      } as unknown as DataFrame);

      render(
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'table A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT t. FROM `table A` as t' } as ExpressionQuery}
          queries={[{ refId: 'table A' }]}
        />
      );

      const completionProvider = SqlEditorMock.mock.calls[0][0].completionProvider;
      if (!completionProvider?.columns) {
        throw new Error('Expected columns completion provider');
      }

      await expect(completionProvider.columns({ table: 'table A' })).resolves.toEqual([
        { label: 'time', insertText: 'time', kind: 'column', boost: 50 },
        { label: '__value__', insertText: '__value__', kind: 'column', boost: 50 },
      ]);
      expect(runMetaSQLExprQuery.mock.calls[0][0].rawSql).toBe('SELECT * FROM `table A` LIMIT 1');
      expect(runMetaSQLExprQuery.mock.calls[0][2]).toEqual([{ refId: 'table A' }]);
    });

    it('maps fetched fields to legacy editor column completions', async () => {
      setTestFlags({ sqlExpressionsColumnAutoComplete: true });

      const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery').mockResolvedValue({
        fields: [{ name: 'metric value', type: 'number', config: {}, values: [] }],
        length: 1,
      } as unknown as DataFrame);

      render(
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[{ refId: 'A' }]}
        />
      );

      const getCompletionProvider = SQLEditorMock.mock.calls[0][0].language?.completionProvider;

      if (typeof getCompletionProvider === 'undefined') {
        throw new Error('Expected legacy completion provider');
      }

      const monaco = {} as Parameters<typeof getCompletionProvider>[0];
      const sqlLanguage = {} as Parameters<typeof getCompletionProvider>[1];
      const completionProvider = getCompletionProvider(monaco, sqlLanguage);
      const resolveColumns = completionProvider.columns?.resolve;
      if (!resolveColumns) {
        throw new Error('Expected legacy column completion resolver');
      }

      await expect(resolveColumns({ table: 'A' })).resolves.toEqual([
        { name: 'metric value', completion: '`metric value`', kind: 'Field' },
      ]);
      expect(runMetaSQLExprQuery).toHaveBeenCalled();
    });
  });

  it('provides allowed functions for completion', () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    render(
      <SqlExpr
        onChange={jest.fn()}
        refIds={[{ value: 'A' }]}
        query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
        queries={[]}
      />
    );

    const completionProvider = SqlEditorMock.mock.calls[0][0].completionProvider;

    expect(completionProvider?.functions?.()).toEqual(
      ALLOWED_FUNCTIONS.map((func) => ({ label: func, insertText: func, kind: 'function' }))
    );
  });

  describe('error context', () => {
    it('collects multiple error messages from metadata', () => {
      setTestFlags({ sqlExpressionsCodeMirror: true });

      render(
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[]}
          metadata={
            {
              data: {
                series: [],
                errors: [{ message: 'first error' }, {}, { message: 'second error' }],
              },
            } as unknown as SqlExprProps['metadata']
          }
        />
      );

      expect(SqlQueryActionsMock.mock.calls[0][0].errorContext).toEqual(['first error', 'second error']);
    });

    it('falls back to a single legacy error message from metadata', () => {
      setTestFlags({ sqlExpressionsCodeMirror: true });

      render(
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[]}
          metadata={
            {
              data: {
                series: [],
                error: { message: 'legacy error' },
              },
            } as unknown as SqlExprProps['metadata']
          }
        />
      );

      expect(SqlQueryActionsMock.mock.calls[0][0].errorContext).toEqual(['legacy error']);
    });
  });

  it('builds query context from metadata datasources and series', () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    render(
      <SqlExpr
        onChange={jest.fn()}
        refIds={[{ value: 'A' }]}
        query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
        queries={[]}
        metadata={
          {
            queries: [{ refId: 'A', datasource: { type: 'prometheus' } }],
            data: {
              series: [{ length: 3 }, { length: 2 }],
              request: {},
            },
          } as unknown as SqlExprProps['metadata']
        }
      />
    );

    expect(SqlQueryActionsMock.mock.calls[0][0].queryContext).toEqual(
      expect.objectContaining({
        datasources: ['prometheus'],
        totalRows: 5,
      })
    );
  });

  it('runs the query on cmd/ctrl + Enter from inside the editor', async () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onRunQuery = jest.fn();

    const { getByTestId } = render(
      <SqlExpr
        onChange={jest.fn()}
        refIds={[{ value: 'A' }]}
        query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
        queries={[]}
        onRunQuery={onRunQuery}
      />
    );

    getByTestId('sql-editor').dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, bubbles: true })
    );

    await waitFor(() => {
      expect(onRunQuery).toHaveBeenCalled();
    });
    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_expression_interaction',
      expect.objectContaining({ action: 'execute_expression', expression_type: 'sql' })
    );
  });

  it('does not run the query when cmd/ctrl + Enter fires outside the editor', async () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onRunQuery = jest.fn();

    render(
      <SqlExpr
        onChange={jest.fn()}
        refIds={[{ value: 'A' }]}
        query={{ refId: 'expr1', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
        queries={[]}
        onRunQuery={onRunQuery}
      />
    );

    // Target is document, i.e. focus in some other editor on the page. The old global listener stole this.
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true }));
    });

    expect(onRunQuery).not.toHaveBeenCalled();
  });

  it('only runs the query for the editor instance that received the shortcut', async () => {
    setTestFlags({ sqlExpressionsCodeMirror: true });

    const onRunQueryA = jest.fn();
    const onRunQueryB = jest.fn();

    const { getAllByTestId } = render(
      <>
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'A' }]}
          query={{ refId: 'exprA', type: 'sql', expression: 'SELECT * FROM A' } as ExpressionQuery}
          queries={[]}
          onRunQuery={onRunQueryA}
        />
        <SqlExpr
          onChange={jest.fn()}
          refIds={[{ value: 'B' }]}
          query={{ refId: 'exprB', type: 'sql', expression: 'SELECT * FROM B' } as ExpressionQuery}
          queries={[]}
          onRunQuery={onRunQueryB}
        />
      </>
    );

    const [firstEditor] = getAllByTestId('sql-editor');
    firstEditor.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, bubbles: true }));

    await waitFor(() => {
      expect(onRunQueryA).toHaveBeenCalled();
    });
    expect(onRunQueryB).not.toHaveBeenCalled();
  });
});

describe('Schema Inspector feature toggle', () => {
  const defaultProps: SqlExprProps = {
    onChange: jest.fn(),
    refIds: [{ value: 'A' }],
    query: { refId: 'expression_1', type: ExpressionQueryType.sql, expression: `SELECT * FROM A LIMIT 10` },
    queries: [],
  };

  describe('when feature enabled', () => {
    testWithFeatureToggles({ enable: ['queryService', 'grafanaAPIServerWithExperimentalAPIs'] });

    afterEach(() => {
      localStorage.removeItem('grafana.sql-expression.schema-inspector-open');
      jest.clearAllMocks();
      mockBackendSrv.post.mockResolvedValue({
        kind: 'SQLSchemaResponse',
        apiVersion: 'query.grafana.app/v0alpha1',
        sqlSchemas: {},
      });
      mockDataSourceSrv.get.mockResolvedValue({
        getRef: () => ({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
      });
    });

    it('renders panel open by default', async () => {
      const { findByText } = render(<SqlExpr {...defaultProps} />);

      expect(await findByText('No schema information available')).toBeInTheDocument();
    });

    it('closes panel and shows reopen button when close button clicked', async () => {
      const { queryByText, getByText, findByText } = render(<SqlExpr {...defaultProps} />);

      expect(queryByText('No schema information available')).toBeInTheDocument();

      const closeButton = getByText('Schema inspector');
      await userEvent.click(closeButton);

      expect(queryByText('No schema information available')).not.toBeInTheDocument();
      expect(await findByText('Schema inspector')).toBeInTheDocument();
    });

    it('reopens panel when Open schema inspector button clicked after closing', async () => {
      const { queryByText, getByText } = render(<SqlExpr {...defaultProps} />);

      const closeButton = getByText('Schema inspector');
      await userEvent.click(closeButton);

      expect(queryByText('No schema information available')).not.toBeInTheDocument();

      const reopenButton = getByText('Schema inspector');
      await userEvent.click(reopenButton);

      expect(queryByText('No schema information available')).toBeInTheDocument();
    });

    it('renders tabs for multiple query refIds', async () => {
      mockBackendSrv.post.mockResolvedValue({
        kind: 'SQLSchemaResponse',
        apiVersion: 'query.grafana.app/v0alpha1',
        sqlSchemas: {
          A: { columns: [], sampleRows: [] },
          B: { columns: [], sampleRows: [] },
          C: { columns: [], sampleRows: [] },
        },
      });

      const propsWithQueries = {
        ...defaultProps,
        queries: [{ refId: 'A' }, { refId: 'B' }, { refId: 'C' }],
      };

      const { findByRole } = render(<SqlExpr {...propsWithQueries} />);

      expect(await findByRole('tab', { name: 'A' })).toBeInTheDocument();
      expect(await findByRole('tab', { name: 'B' })).toBeInTheDocument();
      expect(await findByRole('tab', { name: 'C' })).toBeInTheDocument();
    });

    it('sends interpolated source queries to sqlschemas', async () => {
      const sourceQuery = {
        refId: 'A',
        datasource: { uid: 'prometheus-uid', type: 'prometheus' },
        expr: 'up{job="$job"}',
      };
      const interpolatedQuery = {
        ...sourceQuery,
        expr: 'up{job="api"}',
      };
      const scopedVars: ScopedVars = {
        job: { text: 'api', value: 'api' },
      };
      const filters: AdHocVariableFilter[] = [{ key: 'cluster', operator: '=', value: 'prod' }];
      const interpolateVariablesInQueries = jest.fn().mockReturnValue([interpolatedQuery]);

      mockDataSourceSrv.get.mockResolvedValueOnce({ interpolateVariablesInQueries });

      render(<SqlExpr {...defaultProps} queries={[sourceQuery]} metadata={mockMetadata({ scopedVars, filters })} />);

      await waitFor(() => {
        expect(mockBackendSrv.post).toHaveBeenCalled();
      });

      expect(interpolateVariablesInQueries).toHaveBeenCalledWith([sourceQuery], scopedVars, filters);

      const calls = mockBackendSrv.post.mock.calls;
      expect(calls[calls.length - 1][1].queries).toEqual([interpolatedQuery]);
    });

    it('refetches sqlschemas when interpolation context arrives after mount', async () => {
      const sourceQuery = {
        refId: 'A',
        datasource: { uid: 'prometheus-uid', type: 'prometheus' },
        expr: 'up{job="$job"}',
      };
      const scopedVars: ScopedVars = {
        job: { text: 'api', value: 'api' },
      };
      const interpolateVariablesInQueries = jest.fn(([query], vars) => [
        {
          ...query,
          expr: vars.job ? 'up{job="api"}' : query.expr,
        },
      ]);

      mockDataSourceSrv.get.mockResolvedValue({ interpolateVariablesInQueries });

      const { rerender } = render(<SqlExpr {...defaultProps} queries={[sourceQuery]} />);

      await waitFor(() => {
        expect(mockBackendSrv.post).toHaveBeenCalledTimes(1);
      });

      rerender(<SqlExpr {...defaultProps} queries={[sourceQuery]} metadata={mockMetadata({ scopedVars })} />);

      await waitFor(() => {
        expect(mockBackendSrv.post).toHaveBeenCalledTimes(2);
      });

      expect(mockBackendSrv.post.mock.calls[0][1].queries).toEqual([sourceQuery]);
      expect(mockBackendSrv.post.mock.calls[1][1].queries).toEqual([{ ...sourceQuery, expr: 'up{job="api"}' }]);
    });
    describe('column autocomplete', () => {
      const SqlEditorMock = jest.mocked(SqlEditor);

      const schemaColumn = (name: string, mysqlType: string) => ({
        name,
        mysqlType,
        dataFrameFieldType: mysqlType,
        nullable: true,
      });

      const mockSchemas = (sqlSchemas: Record<string, unknown>) =>
        mockBackendSrv.post.mockResolvedValue({
          kind: 'SQLSchemaResponse',
          apiVersion: 'query.grafana.app/v0alpha1',
          sqlSchemas,
        });

      const getLatestColumns = (table: string) => {
        const columns = SqlEditorMock.mock.lastCall?.[0].completionProvider?.columns;
        if (!columns) {
          throw new Error('Expected columns completion provider');
        }
        return columns({ table });
      };

      // Completions can refetch schemas, which updates hook state, so they run inside act().
      const requestColumns = async (...tables: string[]) => {
        let columns: Array<Awaited<ReturnType<typeof getLatestColumns>>> = [];
        await act(async () => {
          columns = await Promise.all(tables.map(getLatestColumns));
        });
        return columns;
      };

      beforeEach(() => {
        setTestFlags({ sqlExpressionsCodeMirror: true, sqlExpressionsColumnAutoComplete: true });
        SqlEditorMock.mockClear();
      });

      afterEach(async () => {
        await act(async () => {
          setTestFlags({});
        });
      });

      it('suggests schema columns for a hidden source query without running a metadata query', async () => {
        const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery');
        mockSchemas({
          A: { columns: [schemaColumn('time', 'DATETIME'), schemaColumn('cpu', 'DOUBLE')], sampleRows: [] },
        });

        render(<SqlExpr {...defaultProps} queries={[{ refId: 'A', hide: true }]} />);

        await waitFor(async () => {
          await expect(getLatestColumns('A')).resolves.toEqual([
            { label: 'time', insertText: 'time', kind: 'column', boost: 50 },
            { label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 },
          ]);
        });
        expect(runMetaSQLExprQuery).not.toHaveBeenCalled();

        runMetaSQLExprQuery.mockRestore();
      });

      it('quotes schema column names that need it for quoted refIds', async () => {
        mockSchemas({ 'table A': { columns: [schemaColumn('metric value', 'DOUBLE')], sampleRows: [] } });

        render(<SqlExpr {...defaultProps} refIds={[{ value: 'table A' }]} queries={[{ refId: 'table A' }]} />);

        await waitFor(async () => {
          await expect(getLatestColumns('table A')).resolves.toEqual([
            { label: 'metric value', insertText: '`metric value`', kind: 'column', boost: 50 },
          ]);
        });
      });

      it('suggests schema columns through a table alias in the editor completion source', async () => {
        mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });

        render(<SqlExpr {...defaultProps} queries={[{ refId: 'A', hide: true }]} />);

        const sql = 'SELECT a. FROM A AS a';
        const pos = 'SELECT a.'.length;

        await waitFor(async () => {
          const completionProvider = SqlEditorMock.mock.lastCall?.[0].completionProvider;
          if (!completionProvider) {
            throw new Error('Expected completion provider');
          }
          const context = new CompletionContext(
            EditorState.create({ doc: sql, extensions: [sqlLanguage({ dialect: MySQL })] }),
            pos,
            true
          );
          const result = await getSqlCompletionSource(completionProvider)(context);
          expect(result?.options.map((option) => option.label)).toEqual(['cpu']);
        });
      });

      it('matches schema tables case-insensitively like the SQL expression backend', async () => {
        mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });

        render(<SqlExpr {...defaultProps} queries={[{ refId: 'A' }]} />);

        await waitFor(async () => {
          await expect(getLatestColumns('a')).resolves.toEqual([
            { label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 },
          ]);
        });
      });

      it('drops previously loaded schema columns when a schema refetch fails', async () => {
        mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
        const queries = [{ refId: 'A' }];

        const { rerender } = render(<SqlExpr {...defaultProps} queries={queries} />);

        await waitFor(async () => {
          await expect(getLatestColumns('A')).resolves.toEqual([
            { label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 },
          ]);
        });

        mockBackendSrv.post.mockRejectedValue(new Error('boom'));
        // New interpolation context triggers a schema refetch.
        rerender(
          <SqlExpr
            {...defaultProps}
            queries={queries}
            metadata={mockMetadata({ scopedVars: { job: { text: 'api', value: 'api' } } })}
          />
        );

        await waitFor(() => expect(mockBackendSrv.post).toHaveBeenCalledTimes(2));
        expect(await requestColumns('A')).toEqual([[]]);
      });

      it.each([
        { desc: 'the schema has no entry for the table', setup: () => mockSchemas({}) },
        {
          desc: 'the table schema has an error',
          setup: () =>
            mockSchemas({
              A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [], error: 'conversion failed' },
            }),
        },
        { desc: 'the schema request fails', setup: () => mockBackendSrv.post.mockRejectedValue(new Error('boom')) },
      ])('suggests no columns and skips the metadata query when $desc', async ({ setup }) => {
        const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery');
        setup();

        render(<SqlExpr {...defaultProps} queries={[{ refId: 'A' }]} />);

        // Wait for the schema request to settle so the assertion runs against the loaded state.
        await waitFor(() => expect(mockBackendSrv.post).toHaveBeenCalled());
        await act(async () => {});

        await expect(getLatestColumns('A')).resolves.toEqual([]);
        expect(runMetaSQLExprQuery).not.toHaveBeenCalled();

        runMetaSQLExprQuery.mockRestore();
      });

      describe('when source queries change after the last schema fetch', () => {
        const expressionQuery = defaultProps.query;
        const queryA = { refId: 'A', datasource: { uid: 'prom', type: 'prometheus' }, expr: 'up' };
        const editQueryA = (expr: string) => ({ ...queryA, expr });

        const renderWithSourceQueries = async (queries: SqlExprProps['queries']) => {
          const view = render(<SqlExpr {...defaultProps} queries={queries} />);
          await waitFor(() => expect(mockBackendSrv.post).toHaveBeenCalledTimes(1));
          return view;
        };

        it('refetches schemas and suggests columns for a newly added source query', async () => {
          mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
          const { rerender } = await renderWithSourceQueries([queryA, expressionQuery]);

          const queryB = { refId: 'B', datasource: { uid: 'prom', type: 'prometheus' }, expr: 'mem' };
          mockSchemas({
            A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] },
            B: { columns: [schemaColumn('bytes', 'BIGINT')], sampleRows: [] },
          });
          rerender(
            <SqlExpr
              {...defaultProps}
              refIds={[{ value: 'A' }, { value: 'B' }]}
              queries={[queryA, queryB, expressionQuery]}
            />
          );

          expect(await requestColumns('B')).toEqual([
            [{ label: 'bytes', insertText: 'bytes', kind: 'column', boost: 50 }],
          ]);
          expect(mockBackendSrv.post).toHaveBeenCalledTimes(2);
          expect(mockBackendSrv.post.mock.calls[1][1].queries.map((q: { refId: string }) => q.refId)).toEqual([
            'A',
            'B',
            'expression_1',
          ]);
        });

        it('refetches schemas and suggests the new columns for an edited source query', async () => {
          mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
          const { rerender } = await renderWithSourceQueries([queryA, expressionQuery]);

          mockSchemas({ A: { columns: [schemaColumn('mem', 'DOUBLE')], sampleRows: [] } });
          rerender(<SqlExpr {...defaultProps} queries={[editQueryA('mem'), expressionQuery]} />);

          expect(await requestColumns('A')).toEqual([[{ label: 'mem', insertText: 'mem', kind: 'column', boost: 50 }]]);
          expect(mockBackendSrv.post).toHaveBeenCalledTimes(2);
        });

        it('shows the refetched schemas in Schema Inspector after a completion', async () => {
          mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
          const { rerender, findByText } = await renderWithSourceQueries([queryA, expressionQuery]);

          mockSchemas({ A: { columns: [schemaColumn('mem', 'DOUBLE')], sampleRows: [] } });
          rerender(<SqlExpr {...defaultProps} queries={[editQueryA('mem'), expressionQuery]} />);
          await requestColumns('A');

          expect(await findByText('mem')).toBeInTheDocument();
        });

        it('does not refetch schemas while source queries are edited without requesting completions', async () => {
          mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
          const { rerender } = await renderWithSourceQueries([queryA, expressionQuery]);

          for (const expr of ['m', 'me', 'mem']) {
            rerender(<SqlExpr {...defaultProps} queries={[editQueryA(expr), expressionQuery]} />);
          }
          await act(async () => {});

          expect(mockBackendSrv.post).toHaveBeenCalledTimes(1);
        });

        it('sends one schema request for concurrent completions after a source query change', async () => {
          mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
          const { rerender } = await renderWithSourceQueries([queryA, expressionQuery]);

          mockSchemas({ A: { columns: [schemaColumn('mem', 'DOUBLE')], sampleRows: [] } });
          rerender(<SqlExpr {...defaultProps} queries={[editQueryA('mem'), expressionQuery]} />);

          const memColumn = [{ label: 'mem', insertText: 'mem', kind: 'column', boost: 50 }];
          expect(await requestColumns('A', 'a')).toEqual([memColumn, memColumn]);
          expect(mockBackendSrv.post).toHaveBeenCalledTimes(2);
        });

        it('keeps the newer schemas when an older schema request resolves last', async () => {
          const resolvers: Array<(response: unknown) => void> = [];
          mockBackendSrv.post.mockImplementation(() => new Promise((resolve) => resolvers.push(resolve)));
          const schemasWith = (column: string) => ({
            kind: 'SQLSchemaResponse',
            apiVersion: 'query.grafana.app/v0alpha1',
            sqlSchemas: { A: { columns: [schemaColumn(column, 'DOUBLE')], sampleRows: [] } },
          });

          const { rerender, findByText, queryByText } = await renderWithSourceQueries([queryA, expressionQuery]);
          rerender(<SqlExpr {...defaultProps} queries={[editQueryA('mem'), expressionQuery]} />);

          const pendingColumns = requestColumns('A');
          await waitFor(() => expect(resolvers).toHaveLength(2));
          resolvers[1](schemasWith('mem'));
          resolvers[0](schemasWith('cpu'));

          expect(await pendingColumns).toEqual([[{ label: 'mem', insertText: 'mem', kind: 'column', boost: 50 }]]);
          expect(await findByText('mem')).toBeInTheDocument();
          expect(queryByText('cpu')).not.toBeInTheDocument();
        });

        it('does not refetch schemas when only the SQL expression itself changes', async () => {
          mockSchemas({ A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } });
          const { rerender } = await renderWithSourceQueries([queryA, expressionQuery]);

          const editedExpression = { ...expressionQuery, expression: 'SELECT cpu FROM A' };
          rerender(<SqlExpr {...defaultProps} query={editedExpression} queries={[queryA, editedExpression]} />);

          expect(await requestColumns('A')).toEqual([[{ label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 }]]);
          expect(mockBackendSrv.post).toHaveBeenCalledTimes(1);
        });
      });

      describe('when the schema request is slow', () => {
        beforeEach(() => {
          jest.useFakeTimers();
        });

        afterEach(() => {
          jest.useRealTimers();
        });

        it('returns function completions without columns once the schema wait times out', async () => {
          mockBackendSrv.post.mockReturnValue(new Promise(() => {}));

          render(<SqlExpr {...defaultProps} queries={[{ refId: 'A' }]} />);
          await waitFor(() => expect(mockBackendSrv.post).toHaveBeenCalledTimes(1));

          const completionProvider = SqlEditorMock.mock.lastCall?.[0].completionProvider;
          if (!completionProvider) {
            throw new Error('Expected completion provider');
          }
          const sql = 'SELECT  FROM A';
          const context = new CompletionContext(
            EditorState.create({ doc: sql, extensions: [sqlLanguage({ dialect: MySQL })] }),
            'SELECT '.length,
            true
          );

          const pendingResult = getSqlCompletionSource(completionProvider)(context);
          await act(() => jest.advanceTimersByTimeAsync(1500));

          expect((await pendingResult)?.options.map((option) => option.label)).toEqual(ALLOWED_FUNCTIONS);
        });

        it('suggests columns from a timed-out schema request on the next completion without refetching', async () => {
          let resolveSchemas: (response: unknown) => void = () => {};
          mockBackendSrv.post.mockReturnValue(new Promise((resolve) => (resolveSchemas = resolve)));

          render(<SqlExpr {...defaultProps} queries={[{ refId: 'A' }]} />);
          await waitFor(() => expect(mockBackendSrv.post).toHaveBeenCalledTimes(1));

          const timedOutColumns = getLatestColumns('A');
          await act(() => jest.advanceTimersByTimeAsync(1500));
          await expect(timedOutColumns).resolves.toEqual([]);

          await act(async () => {
            resolveSchemas({
              kind: 'SQLSchemaResponse',
              apiVersion: 'query.grafana.app/v0alpha1',
              sqlSchemas: { A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } },
            });
          });

          expect(await requestColumns('A')).toEqual([[{ label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 }]]);
          expect(mockBackendSrv.post).toHaveBeenCalledTimes(1);
        });
      });

      it('waits for an in-flight schema fetch and suggests its columns without a metadata query', async () => {
        const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery');
        let resolveSchemas: (response: unknown) => void = () => {};
        mockBackendSrv.post.mockReturnValue(new Promise((resolve) => (resolveSchemas = resolve)));

        render(<SqlExpr {...defaultProps} queries={[{ refId: 'A' }]} />);
        await waitFor(() => expect(mockBackendSrv.post).toHaveBeenCalledTimes(1));

        const pendingColumns = requestColumns('A');
        resolveSchemas({
          kind: 'SQLSchemaResponse',
          apiVersion: 'query.grafana.app/v0alpha1',
          sqlSchemas: { A: { columns: [schemaColumn('cpu', 'DOUBLE')], sampleRows: [] } },
        });

        expect(await pendingColumns).toEqual([[{ label: 'cpu', insertText: 'cpu', kind: 'column', boost: 50 }]]);
        expect(mockBackendSrv.post).toHaveBeenCalledTimes(1);
        expect(runMetaSQLExprQuery).not.toHaveBeenCalled();

        runMetaSQLExprQuery.mockRestore();
      });
    });
  });

  describe('when feature disabled', () => {
    testWithFeatureToggles({ enable: [] });

    it('does not render panel or button', () => {
      const { queryByText } = render(<SqlExpr {...defaultProps} />);

      expect(queryByText('Schema inspector')).not.toBeInTheDocument();
      expect(queryByText('No schema information available')).not.toBeInTheDocument();
    });
  });
});

describe('fetchSQLFields', () => {
  afterEach(() => {
    jest.restoreAllMocks();
    jest.clearAllMocks();
    mockDataSourceSrv.get.mockResolvedValue({
      getRef: () => ({ uid: 'mock-ds-uid', type: 'mock-ds-type' }),
    });
  });

  it('uses interpolated source queries for autocomplete metadata queries', async () => {
    const sourceQuery = {
      refId: 'A',
      datasource: { uid: 'prometheus-uid', type: 'prometheus' },
      expr: 'up{job="$job"}',
    };
    const interpolatedQuery = {
      ...sourceQuery,
      expr: 'up{job="api"}',
    };
    const scopedVars = {
      job: { text: 'api', value: 'api' },
    };
    const filters: AdHocVariableFilter[] = [{ key: 'cluster', operator: '=', value: 'prod' }];
    const interpolateVariablesInQueries = jest.fn().mockReturnValue([interpolatedQuery]);
    const runMetaSQLExprQuery = jest
      .spyOn(dataSource, 'runMetaSQLExprQuery')
      .mockResolvedValue({ fields: [], length: 0 } as DataFrame);

    mockDataSourceSrv.get.mockResolvedValueOnce({ interpolateVariablesInQueries });

    await fetchSQLFields({ table: 'A' }, [sourceQuery], { scopedVars, filters });

    expect(interpolateVariablesInQueries).toHaveBeenCalledWith([sourceQuery], scopedVars, filters);
    expect(runMetaSQLExprQuery.mock.calls[0][2]).toEqual([interpolatedQuery]);
  });

  it('interpolates sibling queries with the table query but only sends the table query', async () => {
    const datasource = { uid: 'graphite-uid', type: 'graphite' };
    const sibling = { refId: 'A', hide: true, datasource, target: 'metric.a' };
    const table = { refId: 'B', datasource, target: 'sumSeries(#A)' };
    const interpolateVariablesInQueries = jest.fn((queries: DataQuery[]) =>
      queries.map((q) => ({ ...q, interpolated: true }))
    );
    const runMetaSQLExprQuery = jest
      .spyOn(dataSource, 'runMetaSQLExprQuery')
      .mockResolvedValue({ fields: [], length: 0 } as DataFrame);

    mockDataSourceSrv.get.mockResolvedValue({ uid: 'graphite-uid', interpolateVariablesInQueries });

    await fetchSQLFields({ table: 'B' }, [sibling, table]);

    expect(interpolateVariablesInQueries).toHaveBeenCalledTimes(1);
    expect(interpolateVariablesInQueries).toHaveBeenCalledWith([sibling, table], {}, undefined);
    expect(runMetaSQLExprQuery.mock.calls[0][2]).toEqual([{ ...table, interpolated: true }]);
  });

  it('returns no fields without a table and skips metadata queries', async () => {
    const runMetaSQLExprQuery = jest.spyOn(dataSource, 'runMetaSQLExprQuery');

    await expect(fetchSQLFields({}, [{ refId: 'A' }])).resolves.toEqual([]);
    expect(runMetaSQLExprQuery).not.toHaveBeenCalled();
  });

  it('maps SQL field types, icons, and quoted completion values', async () => {
    jest.spyOn(dataSource, 'runMetaSQLExprQuery').mockResolvedValue({
      fields: [
        { name: 'enabled', type: 'BOOLEAN', config: {}, values: [] },
        { name: 'cpu', type: 'FLOAT', config: {}, values: [] },
        { name: 'business_date', type: 'DATE', config: {}, values: [] },
        { name: 'event_time', type: 'TIMESTAMP', config: {}, values: [] },
        { name: 'duration', type: 'TIME', config: {}, values: [] },
        { name: 'message text', type: 'STRING', config: {}, values: [] },
        { name: 'location', type: 'GEOGRAPHY', config: {}, values: [] },
        { name: 'raw', type: 'OTHER', config: {}, values: [] },
      ],
      length: 1,
    } as unknown as DataFrame);

    await expect(fetchSQLFields({ table: 'A' }, [{ refId: 'A' }])).resolves.toEqual([
      expect.objectContaining({ name: 'enabled', value: 'enabled', raqbFieldType: 'boolean', icon: 'toggle-off' }),
      expect.objectContaining({ name: 'cpu', value: 'cpu', raqbFieldType: 'number', icon: 'calculator-alt' }),
      expect.objectContaining({ name: 'business_date', value: 'business_date', raqbFieldType: 'date' }),
      expect.objectContaining({
        name: 'event_time',
        value: 'event_time',
        raqbFieldType: 'datetime',
        icon: 'clock-nine',
      }),
      expect.objectContaining({ name: 'duration', value: 'duration', raqbFieldType: 'time', icon: 'clock-nine' }),
      expect.objectContaining({ name: 'message text', value: '`message text`', raqbFieldType: 'text', icon: 'text' }),
      expect.objectContaining({ name: 'location', value: 'location', raqbFieldType: 'text', icon: 'map' }),
      expect.objectContaining({ name: 'raw', value: 'raw', raqbFieldType: 'text', icon: undefined }),
    ]);
  });
});
