import { css, cx } from '@emotion/css';
import { useBooleanFlagValue } from '@openfeature/react-sdk';
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef } from 'react';
import { useLocalStorage, useMeasure } from 'react-use';
import AutoSizer, { type Size } from 'react-virtualized-auto-sizer';

import { type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { CompletionItemKind, type TableIdentifier } from '@grafana/plugin-ui';
import { reportInteraction } from '@grafana/runtime';
import { useFlagSqlExpressionsColumnAutoComplete } from '@grafana/runtime/internal';
import { type DataQuery } from '@grafana/schema';
import { formatSQL, quoteIdentifierIfNecessary } from '@grafana/sql';
import { Button, Stack, useStyles2 } from '@grafana/ui';

import { type ExpressionQueryEditorProps } from '../../ExpressionQueryEditor';
import { type SqlExpressionQuery } from '../../types';
import { ALLOWED_FUNCTIONS, fetchSQLFields, type FetchSQLFieldsOptions } from '../../utils/metaSqlExpr';
import { SQL_EXPRESSIONS_DIALECT } from '../../utils/sqlIdentifier';
import { QueryToolbox } from '../QueryToolbox';

import { getSqlCompletionProvider as getLegacySqlCompletionProvider } from './CompletionProvider/sqlCompletionProvider';
import { SchemaInspectorPanel } from './SchemaInspector/SchemaInspectorPanel';
import { SqlEditor } from './SqlEditor/SqlEditor';
import { type SqlCompletionProvider } from './SqlEditor/utils';
import { SqlQueryActions } from './SqlQueryActions';
import { useFunctionSignatures } from './hooks/useFunctionSignatures';
import { type SQLSchemaField, type SQLSchemas, useSQLSchemas } from './hooks/useSQLSchemas';

const SQLEditor = lazy(() =>
  import('@grafana/plugin-ui').then((module) => ({
    default: module.SQLEditor,
  }))
);

// Account for the editor border to prevent clipping
const EDITOR_BORDER_ADJUSTMENT = 2; // 1px border on top and bottom
const SCHEMA_INSPECTOR_OPEN_KEY = 'grafana.sql-expression.schema-inspector-open';
// Function completions resolve together with column completions, so a slow schema fetch must not hold them back.
const SCHEMA_COMPLETION_TIMEOUT_MS = 1500;

export interface SqlExprProps {
  refIds: Array<SelectableValue<string>>;
  query: SqlExpressionQuery;
  queries: DataQuery[] | undefined;
  onChange: (query: SqlExpressionQuery) => void;
  onRunQuery?: () => void;
  /** Should the `format` property be set to `alerting`? */
  alerting?: boolean;
  metadata?: ExpressionQueryEditorProps;
}

export const SqlExpr = ({ onChange, refIds, query, alerting = false, queries, metadata, onRunQuery }: SqlExprProps) => {
  const vars = useMemo(() => refIds.map((v) => v.value!), [refIds]);
  const containerRef = useRef<HTMLDivElement>(null);
  const interpolationScopedVars = metadata?.data?.request?.scopedVars;
  const interpolationFilters = metadata?.data?.request?.filters;
  const interpolationRange = metadata?.range;
  const useCodeMirrorEditor = useBooleanFlagValue('sqlExpressionsCodeMirror', false);
  const columnAutoCompleteEnabled = useFlagSqlExpressionsColumnAutoComplete();

  // Signature metadata is large, so it is loaded lazily only for the CodeMirror path.
  const functionSignatures = useFunctionSignatures(useCodeMirrorEditor);

  const {
    schemas,
    loading: schemasLoading,
    error: schemasError,
    isFeatureEnabled: isSchemasFeatureEnabled,
    refetch: refetchSchemas,
    getCurrentSchemas,
  } = useSQLSchemas({
    queries,
    expressionRefId: query.refId,
    enabled: true,
    timeRange: interpolationRange,
    scopedVars: interpolationScopedVars,
    filters: interpolationFilters,
  });

  const completionProvider = useMemo<SqlCompletionProvider>(
    () => ({
      tables: () =>
        refIds.map((refId) => {
          const name = refId.value || refId.label || '';

          return {
            label: refId.label || refId.value || '',
            // Quote names that need it (e.g. spaces) so the inserted FROM clause parses and runs on the MySQL backend.
            insertText: quoteIdentifierIfNecessary(name, SQL_EXPRESSIONS_DIALECT),
            kind: 'table',
            boost: 99,
          };
        }),
      columns: async ({ table }) => {
        if (!columnAutoCompleteEnabled) {
          return [];
        }

        // Share Schema Inspector's source of truth: it reflects SQL-converted columns and includes hidden queries.
        // Waiting for current schemas keeps completions and Schema Inspector in agreement after source queries change.
        if (isSchemasFeatureEnabled) {
          if (!table) {
            return [];
          }
          // The fetch keeps running after a timeout, so the next completion picks up its columns.
          const currentSchemas = await resolveWithin(getCurrentSchemas(), SCHEMA_COMPLETION_TIMEOUT_MS);
          if (!currentSchemas) {
            return [];
          }
          const tableSchema = findTableSchema(currentSchemas.sqlSchemas, table);
          return tableSchema?.error ? [] : toSchemaColumnCompletions(tableSchema?.columns);
        }

        try {
          return await fetchFields(table, queries || [], {
            range: interpolationRange,
            scopedVars: interpolationScopedVars,
            filters: interpolationFilters,
          });
        } catch {
          return [];
        }
      },
      functions: () =>
        ALLOWED_FUNCTIONS.map((func) => ({
          label: func,
          insertText: func,
          kind: 'function',
        })),
    }),
    [
      columnAutoCompleteEnabled,
      getCurrentSchemas,
      interpolationFilters,
      interpolationRange,
      interpolationScopedVars,
      isSchemasFeatureEnabled,
      queries,
      refIds,
    ]
  );

  const legacyCompletionProvider = useMemo(
    () =>
      getLegacySqlCompletionProvider({
        getFields: (identifier: TableIdentifier) =>
          fetchLegacyFields(identifier, queries || [], {
            range: interpolationRange,
            scopedVars: interpolationScopedVars,
            filters: interpolationFilters,
          }),
        refIds,
        columnAutoCompleteEnabled,
      }),
    [columnAutoCompleteEnabled, interpolationFilters, interpolationRange, interpolationScopedVars, queries, refIds]
  );

  // Define the language definition for MySQL syntax highlighting and autocomplete
  const EDITOR_LANGUAGE_DEFINITION = {
    id: 'mysql',
    completionProvider: legacyCompletionProvider,
    formatter: formatSQL,
  };

  // Quote the seeded table name so refIds with spaces or special characters produce a runnable query.
  const initialTable = quoteIdentifierIfNecessary(vars[0] || 'table name', SQL_EXPRESSIONS_DIALECT);
  const initialQuery = `SELECT
  *
FROM
  ${initialTable}
LIMIT
  10`;

  const [toolboxRef, toolboxMeasure] = useMeasure<HTMLDivElement>();
  const [isSchemaInspectorOpen = true, setIsSchemaInspectorOpen] = useLocalStorage(SCHEMA_INSPECTOR_OPEN_KEY, true);

  const styles = useStyles2((theme) => getStyles(theme));

  const queryContext = useMemo(
    () => ({
      alerting,
      panelId: metadata?.data?.request?.panelPluginId,
      queries: metadata?.queries,
      dashboardContext: {
        dashboardTitle: metadata?.data?.request?.dashboardTitle ?? '',
        panelName: metadata?.data?.request?.panelName ?? '',
      },
      datasources: metadata?.queries?.map((query) => query.datasource?.type ?? '') ?? [],
      totalRows: metadata?.data?.series.reduce((sum, frame) => sum + frame.length, 0),
      requestTime: metadata?.data?.request?.endTime
        ? metadata?.data?.request?.endTime - metadata?.data?.request?.startTime
        : -1,
      numberOfQueries: metadata?.data?.request?.targets?.length ?? 0,
    }),
    [alerting, metadata]
  );

  const metadataData = metadata?.data;
  const errorContext = useMemo(() => {
    if (!metadataData) {
      return [];
    }

    const errors: string[] = [];

    // Handle multiple errors (preferred)
    if (metadataData.errors?.length) {
      errors.push(...metadataData.errors.map((err) => err.message).filter((msg): msg is string => Boolean(msg)));
    }
    // Handle legacy single error
    else if (metadataData.error?.message) {
      errors.push(metadataData.error.message);
    }

    return errors;
  }, [metadataData]);

  const onEditorChange = (expression: string) => {
    onChange({
      ...query,
      expression,
      format: alerting ? 'alerting' : undefined,
    });
  };

  const executeQuery = useCallback(() => {
    if (onRunQuery) {
      reportInteraction('dashboards_expression_interaction', {
        action: 'execute_expression',
        expression_type: 'sql',
        context: 'expression_editor',
      });

      onRunQuery();
    }

    refetchSchemas();
  }, [onRunQuery, refetchSchemas]);

  // Call the onChange method once so we have access to the initial query in consuming components
  // But only if expression is empty
  useEffect(() => {
    if (!query.expression) {
      onEditorChange(initialQuery);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // cmd/ctrl + enter to run query
  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      const isMac = navigator.userAgent.includes('Mac');
      const isCmdOrCtrl = isMac ? event.metaKey : event.ctrlKey;
      const target = event.target;

      // Only handle the shortcut when it originates inside this editor. The listener is on document at
      // capture phase (to win the shortcut over the inner code editor), so without this guard every mounted
      // instance would fire and it would steal cmd/ctrl+enter from other editors on the page.
      if (isCmdOrCtrl && event.key === 'Enter' && target instanceof Node && containerRef.current?.contains(target)) {
        event.preventDefault();
        event.stopPropagation();
        executeQuery();
      }
    };

    document.addEventListener('keydown', handleKeyDown, true);
    return () => document.removeEventListener('keydown', handleKeyDown, true);
  }, [executeQuery]);

  const renderButtons = () => (
    <Stack direction="row" alignItems="center" justifyContent="space-between" wrap>
      <SqlQueryActions
        executeQuery={executeQuery}
        currentQuery={query.expression || ''}
        queryContext={queryContext}
        refIds={vars}
        initialQuery={initialQuery}
        errorContext={errorContext}
        schemas={schemas?.sqlSchemas ?? null}
      />
      {isSchemasFeatureEnabled && (
        <Button
          icon={isSchemaInspectorOpen ? 'eye' : 'eye-slash'}
          onClick={() => setIsSchemaInspectorOpen(!isSchemaInspectorOpen)}
          size="sm"
          variant="secondary"
          fill="outline"
        >
          <Trans i18nKey="expressions.sql-schema.schema-inspector">Schema inspector</Trans>
        </Button>
      )}
    </Stack>
  );

  const renderQueryToolbox = ({ formatQuery }: { formatQuery: () => void }) => (
    <div ref={toolboxRef}>
      <QueryToolbox query={query} onFormatCode={formatQuery} />
    </div>
  );

  const renderMainContent = () => (
    <div
      className={cx(styles.contentContainer, {
        [styles.contentContainerWithSchema]: isSchemaInspectorOpen && isSchemasFeatureEnabled,
      })}
    >
      <div className={styles.editorContainer}>
        <AutoSizer>
          {({ width, height }: Size) => {
            const editorHeight = height - EDITOR_BORDER_ADJUSTMENT - toolboxMeasure.height;

            return useCodeMirrorEditor ? (
              <div style={{ width }}>
                <SqlEditor
                  value={query.expression ?? initialQuery}
                  onChange={onEditorChange}
                  completionProvider={completionProvider}
                  functionSignatures={functionSignatures}
                  formatter={formatSQL}
                  height={editorHeight}
                  ariaLabel={t('expressions.sql-expression.editor.aria-label', 'SQL expression editor')}
                >
                  {renderQueryToolbox}
                </SqlEditor>
              </div>
            ) : (
              <Suspense fallback={null}>
                <SQLEditor
                  query={query.expression ?? initialQuery}
                  onChange={onEditorChange}
                  language={EDITOR_LANGUAGE_DEFINITION}
                  width={width}
                  height={editorHeight}
                >
                  {renderQueryToolbox}
                </SQLEditor>
              </Suspense>
            );
          }}
        </AutoSizer>
      </div>
      {isSchemaInspectorOpen && isSchemasFeatureEnabled && (
        <div className={styles.schemaInspector}>
          <SchemaInspectorPanel schemas={schemas?.sqlSchemas ?? null} loading={schemasLoading} error={schemasError} />
        </div>
      )}
    </div>
  );

  return (
    <div className={styles.mainContainer} data-testid="sql-expression-editor" ref={containerRef}>
      <Stack direction="column" gap={1}>
        {renderButtons()}
        {renderMainContent()}
      </Stack>
    </div>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  mainContainer: css({
    marginTop: theme.spacing(0.5),
  }),
  contentContainer: css({
    minHeight: '250px',
    height: '100%',
    resize: 'vertical',
    overflow: 'hidden',

    display: 'grid',
    gridTemplateColumns: '1fr 0fr',
    gridTemplateAreas: '"editor schema"',
    [theme.transitions.handleMotion('no-preference')]: {
      transition: theme.transitions.create(['grid-template-columns'], {
        duration: theme.transitions.duration.standard,
      }),
    },
  }),
  contentContainerWithSchema: css({
    gridTemplateColumns: '1fr 1fr',
    gap: theme.spacing(1),
  }),
  editorContainer: css({
    gridArea: 'editor',
    height: '100%',
    width: '100%',
    overflow: 'auto',
  }),
  schemaInspector: css({
    gridArea: 'schema',
    height: '100%',
    overflow: 'hidden',
    minWidth: 0,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
});

// SQL expression tables resolve case-insensitively on the backend, so `FROM a` reads refId `A`.
function findTableSchema(sqlSchemas: SQLSchemas, table: string) {
  const refId = Object.keys(sqlSchemas).find((key) => key.toLowerCase() === table.toLowerCase());
  return refId === undefined ? undefined : sqlSchemas[refId];
}

function resolveWithin<T>(promise: Promise<T>, timeoutMs: number): Promise<T | null> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<null>((resolve) => {
    timer = setTimeout(() => resolve(null), timeoutMs);
  });
  return Promise.race([promise, timeout]).finally(() => clearTimeout(timer));
}

function toSchemaColumnCompletions(columns: SQLSchemaField[] | null | undefined) {
  return (columns ?? []).map(({ name }) => ({
    label: name,
    insertText: quoteIdentifierIfNecessary(name, SQL_EXPRESSIONS_DIALECT),
    kind: 'column' as const,
    boost: 50,
  }));
}

async function fetchFields(table: string | undefined, queries: DataQuery[], options: FetchSQLFieldsOptions = {}) {
  const fields = await fetchSQLFields({ table }, queries, options);
  return fields.map((field) => ({ label: field.name, insertText: field.value, kind: 'column' as const, boost: 50 }));
}

async function fetchLegacyFields(
  identifier: TableIdentifier,
  queries: DataQuery[],
  options: FetchSQLFieldsOptions = {}
) {
  const fields = await fetchSQLFields({ table: identifier.table }, queries, options);
  return fields.map((field) => ({ name: field.name, completion: field.value, kind: CompletionItemKind.Field }));
}
