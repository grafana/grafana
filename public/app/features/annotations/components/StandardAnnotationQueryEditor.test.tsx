import { render, act } from '@testing-library/react';
import { of } from 'rxjs';

import { type AnnotationQuery, type DataSourceApi, type DataSourceInstanceSettings } from '@grafana/data';
import { type PromQuery } from '@grafana/prometheus';
import { type DataQuery, type DataSourceRef } from '@grafana/schema';
import { getDashboardSrv } from 'app/features/dashboard/services/DashboardSrv';

import { executeAnnotationQuery } from '../executeAnnotationQuery';
import { updateAnnotationFromSavedQuery, getDataQueryFromAnnotationForSavedQueries } from '../utils/savedQueryUtils';

import { AnnotationQueryEditorActionsWrapper } from './AnnotationQueryEditorActionsWrapper';
import { AnnotationFieldMapper } from './AnnotationResultMapper';
import StandardAnnotationQueryEditor, { type Props as EditorProps } from './StandardAnnotationQueryEditor';

const setup = (customProps: Partial<EditorProps>) => {
  const props: EditorProps = {
    datasource: {} as unknown as DataSourceApi,
    datasourceInstanceSettings: {} as DataSourceInstanceSettings,
    annotation: {} as AnnotationQuery,
    onChange: jest.fn(),
    ...customProps,
  };
  const { rerender } = render(<StandardAnnotationQueryEditor {...props} />);
  return { rerender, props };
};

jest.mock('app/features/dashboard/services/DashboardSrv', () => ({
  getDashboardSrv: jest.fn().mockReturnValue({
    getCurrent: jest.fn().mockReturnValue(null),
  }),
}));

jest.mock('../executeAnnotationQuery', () => ({
  executeAnnotationQuery: jest.fn(),
}));

jest.mock('app/features/dashboard/services/TimeSrv', () => ({
  getTimeSrv: jest.fn().mockReturnValue({
    timeRange: jest.fn().mockReturnValue({}),
  }),
}));

jest.mock('../utils/savedQueryUtils', () => ({
  updateAnnotationFromSavedQuery: jest.fn(),
  getDataQueryFromAnnotationForSavedQueries: jest.fn(),
}));

jest.mock('app/features/explore/QueryLibrary/QueryLibraryContext', () => ({
  useQueryLibraryContext: jest.fn().mockReturnValue({
    renderSavedQueryButtons: jest.fn().mockReturnValue(null),
  }),
}));

jest.mock('../standardAnnotationSupport', () => ({
  ...jest.requireActual('../standardAnnotationSupport'),
  shouldUseLegacyRunner: jest.fn().mockReturnValue(false),
}));

jest.mock('./AnnotationQueryEditorActionsWrapper', () => ({
  AnnotationQueryEditorActionsWrapper: jest.fn(({ children }) => children),
}));

jest.mock('./AnnotationResultMapper', () => ({
  AnnotationFieldMapper: jest.fn(() => null),
}));

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  // Like the real lookup, a template variable keeps the variable as its uid and points to the data source in rawRef
  getDataSourceInstanceSettings: jest.fn(async (ref?: DataSourceRef | null) => {
    if (!ref) {
      return undefined;
    }
    return ref.uid === '${ds}' ? { uid: '${ds}', rawRef: { uid: 'postgres-uid' } } : { uid: ref.uid };
  }),
}));

describe('StandardAnnotationQueryEditor', () => {
  it('should fill out a default query if it is defined and pass it to the Query Editor', () => {
    const { props } = setup({
      annotation: { name: 'initialAnn', target: { refId: 'initialAnnotationRef' } } as AnnotationQuery,

      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          getDefaultQuery: jest.fn().mockImplementation(() => ({ queryType: 'defaultAnnotationsQuery' })),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });
    expect(props.datasource?.annotations?.getDefaultQuery).toBeDefined();
    expect(props.datasource?.annotations?.QueryEditor).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.objectContaining({ queryType: 'defaultAnnotationsQuery', refId: 'initialAnnotationRef' }),
      }),
      undefined
    );
  });

  it('should keep and pass the initial query if the defaultQuery is not defined', () => {
    const { props } = setup({
      annotation: { name: 'initialAnn', target: { refId: 'initialAnnotationRef' } } as AnnotationQuery,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });
    expect(props.datasource?.annotations?.QueryEditor).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.objectContaining({ refId: 'initialAnnotationRef' }),
      }),
      undefined
    );
  });

  it('v2 dashboard - should preserve legacyOptions field when changing target', () => {
    // Setup with annotation that has legacyOptions
    const mockOnChange = jest.fn();
    const { props } = setup({
      annotation: {
        name: 'annotationWithLegacyOptions',
        target: { refId: 'refId1' },
        legacyOptions: {
          expr: 'rate(http_requests_total[5m])',
          queryType: 'range',
        },
        enable: true,
        iconColor: 'red',
        hide: false,
      } as unknown as AnnotationQuery,
      onChange: mockOnChange,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    // Get the onQueryChange function from the component instance
    const componentInstance = (props.datasource.annotations?.QueryEditor as jest.Mock).mock.calls[0][0];

    // Simulate changing the target
    componentInstance.onChange({ refId: 'refId2', newField: 'value' });

    // Check that legacyOptions are preserved
    expect(mockOnChange).toHaveBeenCalledWith(
      expect.objectContaining({
        target: { refId: 'refId2', newField: 'value' },
        legacyOptions: {
          expr: 'rate(http_requests_total[5m])',
          queryType: 'range',
        },
      })
    );
  });

  it('should preserve legacyOptions field when using onAnnotationChange', () => {
    // Setup with annotation that has legacyOptions
    const mockOnChange = jest.fn();
    const { props } = setup({
      annotation: {
        name: 'annotationWithLegacyOptions',
        legacyOptions: {
          expr: 'rate(http_requests_total[5m])',
          queryType: 'range',
        },
        enable: true,
        iconColor: 'blue',
        hide: false,
      } as unknown as AnnotationQuery,
      onChange: mockOnChange,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    // Get the onAnnotationChange function from the component instance
    const componentInstance = (props.datasource.annotations?.QueryEditor as jest.Mock).mock.calls[0][0];

    // Simulate annotation change from child component
    componentInstance.onAnnotationChange({
      name: 'newName',
      iconColor: 'red',
    });

    // Check that legacyOptions are preserved
    expect(mockOnChange).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'newName',
        iconColor: 'red',
        legacyOptions: {
          expr: 'rate(http_requests_total[5m])',
          queryType: 'range',
        },
      })
    );
  });

  it('should handle v2 dashboard annotations with query.spec', () => {
    const { props } = setup({
      annotation: {
        name: 'v2annotation',
        query: {
          kind: 'prometheus',
          spec: {
            expr: 'rate(http_requests_total[5m])',
            refId: 'A',
          },
        },
      } as unknown as AnnotationQuery,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    // Check that query.spec is used as target for QueryEditor
    expect(props.datasource?.annotations?.QueryEditor).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.objectContaining({
          expr: 'rate(http_requests_total[5m])',
          refId: 'A',
        }),
      }),
      undefined
    );
  });

  it('should propagate legacyOptions to root level for v2 dashboards', () => {
    const { props } = setup({
      annotation: {
        name: 'v2annotationWithLegacyOptions',
        query: {
          kind: 'prometheus',
          spec: {
            refId: 'A',
          },
        },
        legacyOptions: {
          expr: 'rate(http_requests_total[5m])',
          legendFormat: '{{method}} {{endpoint}}',
        },
      } as unknown as AnnotationQuery,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    // Check that legacyOptions are propagated to root level for the editor
    expect(props.datasource?.annotations?.QueryEditor).toHaveBeenCalledWith(
      expect.objectContaining({
        annotation: expect.objectContaining({
          name: 'v2annotationWithLegacyOptions',
          query: expect.anything(),
          legacyOptions: expect.anything(),
          expr: 'rate(http_requests_total[5m])',
          legendFormat: '{{method}} {{endpoint}}',
        }),
      }),
      undefined
    );
  });

  it('should handle v1 dashboard with a prop name query but that is not a v2 spec', () => {
    const { props } = setup({
      annotation: {
        name: 'v1WithQueryNoSpec',
        target: { refId: 'AnnoTarget' },
        query: 'abcdefg', // v1 dashboard might have a prop called query, but is not v2, it does not have spec
        datasource: {
          type: 'prometheus',
          uid: 'abc123',
        },
        // v1 dashboards don't have legacyOptions field
        enable: true,
        iconColor: 'red',
        hide: false,
      } as unknown as AnnotationQuery,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    // The QueryEditor is called with the annotation object, we should check that
    // it contains the correct annotation object with our query
    expect(props.datasource?.annotations?.QueryEditor).toHaveBeenCalledWith(
      expect.objectContaining({
        annotation: expect.objectContaining({
          name: 'v1WithQueryNoSpec',
          target: { refId: 'AnnoTarget' },
          // v1 dashboard might have a prop called query, but is not v2, it does not have spec
          query: 'abcdefg',
        }),
        // The query will be the target object after processing
        query: expect.objectContaining({
          refId: 'AnnoTarget',
        }),
      }),
      undefined
    );
  });

  it('should work with v1 dashboards that have target field', () => {
    const { props } = setup({
      annotation: {
        name: 'v1WithTarget',
        target: {
          refId: 'A',
          expr: 'up',
        },
        datasource: {
          type: 'prometheus',
          uid: 'abc123',
        },
        enable: true,
        iconColor: 'green',
        hide: false,
      } as unknown as AnnotationQuery,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    // Should use existing target for v1 dashboards
    expect(props.datasource?.annotations?.QueryEditor).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.objectContaining({
          refId: 'A',
          expr: 'up',
        }),
      }),
      undefined
    );
  });

  it('should handle both onQueryChange and onChange handlers from datasource plugins', () => {
    const mockOnChange = jest.fn();
    const { props } = setup({
      annotation: {
        name: 'annotation',
        target: { refId: 'A' },
        iconColor: 'yellow',
        hide: false,
      } as unknown as AnnotationQuery,
      onChange: mockOnChange,
      datasource: {
        annotations: {
          QueryEditor: jest.fn(() => <div>Editor</div>),
          prepareAnnotation: (annotation: AnnotationQuery) => annotation,
        },
      } as unknown as DataSourceApi,
    });

    const componentInstance = (props.datasource.annotations?.QueryEditor as jest.Mock).mock.calls[0][0];

    // Test onQueryChange handler
    componentInstance.onChange({ refId: 'B', expr: 'new_expr' });
    expect(mockOnChange).toHaveBeenCalledWith(
      expect.objectContaining({
        target: { refId: 'B', expr: 'new_expr' },
      })
    );
    mockOnChange.mockClear();

    // Test onAnnotationChange handler
    componentInstance.onAnnotationChange({
      name: 'updated',
      iconColor: 'blue',
      enable: false,
    });
    expect(mockOnChange).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'updated',
        iconColor: 'blue',
        enable: false,
      })
    );
  });

  describe('verifyDataSource behavior', () => {
    it('should always run prepareAnnotation for proper query formatting', () => {
      const mockPrepareAnnotation = jest.fn((annotation: AnnotationQuery) => annotation);

      setup({
        annotation: {
          name: 'test annotation',
          datasource: { uid: 'prometheus-uid', type: 'prometheus' },
          target: { refId: 'A', expr: 'up' } as PromQuery,
          enable: true,
          iconColor: 'green',
        } as AnnotationQuery,
        datasource: {
          uid: 'testdata-uid',
          type: 'testdata', // Different datasource
          annotations: {
            QueryEditor: jest.fn(() => <div>Editor</div>),
            prepareAnnotation: mockPrepareAnnotation,
          },
        } as unknown as DataSourceApi,
      });

      // The component should always call prepareAnnotation to ensure proper query structure
      expect(mockPrepareAnnotation).toHaveBeenCalledTimes(1);
    });

    it('should run prepareAnnotation for v2 annotations with query.spec', () => {
      const mockPrepareAnnotation = jest.fn((annotation: AnnotationQuery) => annotation);

      setup({
        annotation: {
          name: 'v2 test annotation',
          datasource: { uid: 'prometheus-uid', type: 'prometheus' },
          query: {
            kind: 'prometheus',
            spec: { refId: 'A', expr: 'up' } as PromQuery,
          },
          enable: true,
          iconColor: 'green',
        } as AnnotationQuery,
        datasource: {
          uid: 'testdata-uid',
          type: 'testdata', // Different datasource
          annotations: {
            QueryEditor: jest.fn(() => <div>Editor</div>),
            prepareAnnotation: mockPrepareAnnotation,
          },
        } as unknown as DataSourceApi,
      });

      // The component should call prepareAnnotation to ensure proper query structure
      expect(mockPrepareAnnotation).toHaveBeenCalledTimes(1);
    });

    it('should run prepareAnnotation for clean annotations', () => {
      const mockPrepareAnnotation = jest.fn((annotation: AnnotationQuery) => annotation);

      setup({
        annotation: {
          name: 'clean annotation',
          datasource: { uid: 'prometheus-uid', type: 'prometheus' },
          // No target field = clean annotation
          enable: true,
          iconColor: 'green',
        } as AnnotationQuery,
        datasource: {
          uid: 'testdata-uid',
          type: 'testdata', // Different datasource
          annotations: {
            QueryEditor: jest.fn(() => <div>Editor</div>),
            prepareAnnotation: mockPrepareAnnotation,
          },
        } as unknown as DataSourceApi,
      });

      // The component should call prepareAnnotation
      expect(mockPrepareAnnotation).toHaveBeenCalledTimes(1);
    });

    it('should run prepareAnnotation when datasources match', () => {
      const mockPrepareAnnotation = jest.fn((annotation: AnnotationQuery) => annotation);

      setup({
        annotation: {
          name: 'matching datasource annotation',
          datasource: { uid: 'prometheus-uid', type: 'prometheus' },
          target: { refId: 'A', expr: 'up' } as PromQuery,
          enable: true,
          iconColor: 'green',
        } as AnnotationQuery,
        datasource: {
          uid: 'prometheus-uid',
          type: 'prometheus', // Matches annotation datasource
          annotations: {
            QueryEditor: jest.fn(() => <div>Editor</div>),
            prepareAnnotation: mockPrepareAnnotation,
          },
        } as unknown as DataSourceApi,
      });

      // Should always run prepareAnnotation
      expect(mockPrepareAnnotation).toHaveBeenCalledTimes(1);
    });

    it('should skip prepareAnnotation on next verifyDataSource call after onQueryReplace', async () => {
      // Mocking all dependencies
      const mockPrepareAnnotation = jest.fn((annotation: AnnotationQuery) => annotation);
      const mockOnChange = jest.fn();
      const mockUpdateAnnotation = updateAnnotationFromSavedQuery as jest.MockedFunction<
        typeof updateAnnotationFromSavedQuery
      >;

      // mocks the updateAnnotationFromSavedQuery to return a prepared annotation
      const mockGetDataQuery = getDataQueryFromAnnotationForSavedQueries as jest.MockedFunction<
        typeof getDataQueryFromAnnotationForSavedQueries
      >;

      const originalAnnotation = {
        name: 'test annotation',
        datasource: { uid: 'prometheus-uid', type: 'prometheus' },
        target: { refId: 'A', expr: 'up' } as PromQuery,
        enable: true,
        iconColor: 'green',
      } as AnnotationQuery;

      // this is the method a datasource could implement
      const preparedAnnotation = {
        name: 'test annotation',
        datasource: { uid: 'loki-uid', type: 'loki' },
        target: { refId: 'B', expr: '{job="test"}' },
        enable: true,
        iconColor: 'green',
      } as AnnotationQuery;

      mockUpdateAnnotation.mockResolvedValue(preparedAnnotation);

      // Mock getDataQueryFromAnnotationForSavedQueries to return a basic query
      mockGetDataQuery.mockReturnValue({
        refId: 'Anno',
        datasource: originalAnnotation.datasource,
      });

      const { rerender } = render(
        <StandardAnnotationQueryEditor
          annotation={originalAnnotation}
          datasource={
            {
              uid: 'prometheus-uid',
              type: 'prometheus',
              annotations: {
                QueryEditor: jest.fn(() => <div>Editor</div>),
                prepareAnnotation: mockPrepareAnnotation,
              },
            } as unknown as DataSourceApi
          }
          datasourceInstanceSettings={{} as DataSourceInstanceSettings}
          onChange={mockOnChange}
        />
      );

      // Initial mount should call prepareAnnotation once
      expect(mockPrepareAnnotation).toHaveBeenCalledTimes(1);

      // Call onQueryReplace to set the skipNextVerification flag. The component passes onQueryReplace
      // to AnnotationQueryEditorActionsWrapper, so grab it from the mocked wrapper's props.
      const replacedQuery = {
        refId: 'B',
        expr: '{job="test"}',
        datasource: { uid: 'loki-uid', type: 'loki' },
      } as DataQuery;

      const wrapperCalls = (AnnotationQueryEditorActionsWrapper as jest.Mock).mock.calls;
      const { onQueryReplace } = wrapperCalls[wrapperCalls.length - 1][0];

      await act(async () => {
        await onQueryReplace(replacedQuery);
      });

      // Verify onQueryReplace worked correctly
      expect(mockUpdateAnnotation).toHaveBeenCalledWith(originalAnnotation, replacedQuery);
      expect(mockOnChange).toHaveBeenCalledWith(preparedAnnotation);

      // Reset the mock to track subsequent calls
      mockPrepareAnnotation.mockClear();

      // Create a completely new annotation object to ensure componentDidUpdate is triggered
      const newAnnotation = {
        ...preparedAnnotation,
        // Force a new object reference
        name: preparedAnnotation.name + ' updated',
      };

      // Now simulate componentDidUpdate by re-rendering with the new annotation
      // This should trigger verifyDataSource and with skip logic commented out, should call prepareAnnotation
      act(() => {
        rerender(
          <StandardAnnotationQueryEditor
            annotation={newAnnotation} // New annotation object reference
            datasource={
              {
                uid: 'loki-uid', // Different datasource to match the new annotation
                type: 'loki',
                annotations: {
                  QueryEditor: jest.fn(() => <div>Editor</div>),
                  prepareAnnotation: mockPrepareAnnotation,
                },
              } as unknown as DataSourceApi
            }
            datasourceInstanceSettings={{} as DataSourceInstanceSettings}
            onChange={mockOnChange}
          />
        );
      });

      expect(mockPrepareAnnotation).not.toHaveBeenCalled();
    });
  });

  describe('running the query', () => {
    const getCurrentDashboard = getDashboardSrv().getCurrent as jest.Mock;
    const executeAnnotationQueryMock = executeAnnotationQuery as jest.MockedFunction<typeof executeAnnotationQuery>;

    beforeEach(() => {
      getCurrentDashboard.mockReturnValue({});
      executeAnnotationQueryMock.mockReset();
      executeAnnotationQueryMock.mockReturnValue(of({ events: [] }));
    });

    afterEach(() => {
      getCurrentDashboard.mockReturnValue(null);
    });

    const annotation = {
      name: 'sql annotation',
      target: { refId: 'A', rawSql: 'SELECT 1' },
      enable: true,
      iconColor: 'red',
    } as unknown as AnnotationQuery;

    const datasource = {
      uid: 'postgres-uid',
      type: 'grafana-postgresql-datasource',
      annotations: {
        QueryEditor: jest.fn(() => <div>Editor</div>),
        prepareAnnotation: (a: AnnotationQuery) => a,
      },
    } as unknown as DataSourceApi;

    const renderEditor = (ann: AnnotationQuery, onChange = jest.fn()) => (
      <StandardAnnotationQueryEditor
        annotation={ann}
        datasource={datasource}
        datasourceInstanceSettings={{} as DataSourceInstanceSettings}
        onChange={onChange}
      />
    );

    it('does not run the query when the annotation query is edited', async () => {
      const { rerender } = render(renderEditor(annotation));
      await act(async () => {});
      expect(executeAnnotationQueryMock).toHaveBeenCalledTimes(1);

      for (const rawSql of ['SELECT 1 W', 'SELECT 1 WH', 'SELECT 1 WHE']) {
        await act(async () => {
          rerender(renderEditor({ ...annotation, target: { refId: 'A', rawSql } as DataQuery }));
        });
      }

      expect(executeAnnotationQueryMock).toHaveBeenCalledTimes(1);
    });

    it('runs the query with the latest edit when the query editor asks for it', async () => {
      const onChange = jest.fn();
      render(renderEditor(annotation, onChange));
      await act(async () => {});
      executeAnnotationQueryMock.mockClear();

      const QueryEditor = datasource.annotations!.QueryEditor as jest.Mock;
      const editorProps = QueryEditor.mock.calls[QueryEditor.mock.calls.length - 1][0];
      const newTarget = { refId: 'A', rawSql: 'SELECT 2' };

      // Editors call onChange and onRunQuery back to back, before the parent passes the new annotation down
      await act(async () => {
        editorProps.onChange(newTarget);
        await editorProps.onRunQuery();
      });

      expect(executeAnnotationQueryMock).toHaveBeenCalledTimes(1);
      expect(executeAnnotationQueryMock.mock.calls[0][2]).toEqual(expect.objectContaining({ target: newTarget }));
    });

    it('runs the query with the new mappings when a mapping changes', async () => {
      render(renderEditor(annotation));
      await act(async () => {});
      executeAnnotationQueryMock.mockClear();

      const mapperCalls = (AnnotationFieldMapper as unknown as jest.Mock).mock.calls;
      const { change } = mapperCalls[mapperCalls.length - 1][0];
      const mappings = { text: { value: 'message' } };

      await act(async () => {
        change(mappings);
      });

      expect(executeAnnotationQueryMock).toHaveBeenCalledTimes(1);
      expect(executeAnnotationQueryMock.mock.calls[0][2]).toEqual(expect.objectContaining({ mappings }));
    });

    it.each([
      ['the same data source', { uid: 'postgres-uid', type: 'grafana-postgresql-datasource' }],
      ['a template variable that points to the same data source', { uid: '${ds}' }],
    ])('runs the replaced query when it uses %s', async (_, replacedDatasource) => {
      const replacedAnnotation = {
        ...annotation,
        datasource: replacedDatasource,
        target: { refId: 'A', rawSql: 'SELECT 2' },
      } as unknown as AnnotationQuery;
      (updateAnnotationFromSavedQuery as jest.Mock).mockResolvedValue(replacedAnnotation);

      render(renderEditor(annotation));
      await act(async () => {});
      executeAnnotationQueryMock.mockClear();

      const wrapperCalls = (AnnotationQueryEditorActionsWrapper as jest.Mock).mock.calls;
      const { onQueryReplace } = wrapperCalls[wrapperCalls.length - 1][0];
      await act(async () => {
        await onQueryReplace({ refId: 'A', datasource: replacedDatasource });
      });

      expect(executeAnnotationQueryMock).toHaveBeenCalledTimes(1);
      expect(executeAnnotationQueryMock.mock.calls[0][2]).toEqual(replacedAnnotation);
    });
  });
});
