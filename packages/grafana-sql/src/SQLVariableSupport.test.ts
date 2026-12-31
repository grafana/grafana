import { lastValueFrom, of } from 'rxjs';

import {
  CoreApp,
  type DataFrame,
  type DataQueryRequest,
  type Field,
  FieldType,
  getDefaultTimeRange,
  type ScopedVars,
} from '@grafana/data';
import { EditorMode } from '@grafana/plugin-ui';

import { SQLVariableSupport } from './SQLVariableSupport';
import { migrateVariableQuery, convertFieldsToVariableFields, updateFrame } from './SQLVariableUtils';
import { type SqlDatasource } from './datasource/SqlDatasource';
import { QueryFormat, type SQLQuery, type SQLQueryMeta } from './types';

const refId = 'SQLVariableQueryEditor-VariableQuery';
const sampleQuery = 'SELECT * FROM users';

const field = (name: string, type: FieldType = FieldType.string, values: unknown[] = [1, 2, 3]): Field => ({
  name,
  type,
  values,
  config: {},
});

describe('migrateVariableQuery', () => {
  it('should handle string query', () => {
    const result = migrateVariableQuery(sampleQuery);
    expect(result).toMatchObject({
      refId,
      rawSql: sampleQuery,
      query: sampleQuery,
      editorMode: EditorMode.Code,
      format: QueryFormat.Table,
    });
  });
  it('should handle empty string query', () => {
    const result = migrateVariableQuery('');
    expect(result).toMatchObject({
      refId,
      rawSql: '',
      query: '',
      editorMode: EditorMode.Builder,
      format: QueryFormat.Table,
    });
  });
  it('should handle SQLQuery object with rawSql', () => {
    const rawQuery: SQLQuery = {
      refId: 'A',
      rawSql: sampleQuery,
      format: QueryFormat.Timeseries,
      editorMode: EditorMode.Code,
    };
    const result = migrateVariableQuery(rawQuery);
    expect(result).toStrictEqual({ ...rawQuery, query: sampleQuery });
  });
  it('should preserve all other properties from SQLQuery', () => {
    const rawQuery: SQLQuery = {
      refId: 'C',
      rawSql: sampleQuery,
      alias: 'test_alias',
      dataset: 'test_dataset',
      table: 'test_table',
      meta: { textField: 'name', valueField: 'id' },
    };
    const result = migrateVariableQuery(rawQuery);
    expect(result).toStrictEqual({ ...rawQuery, query: sampleQuery });
  });
});

describe('convertOriginalFieldsToVariableFields', () => {
  describe('no fields available', () => {
    it('should throw error when no fields provided', () => {
      expect(() => convertFieldsToVariableFields([])).toThrow('at least one field expected for variable');
    });
  });
  describe('when meta fields available', () => {
    it('should respect meta.textField and meta.valueField', () => {
      const fields = [field('id', FieldType.number, [3, 4]), field('display_name'), field('category')];
      const meta: SQLQueryMeta = { textField: 'display_name', valueField: 'id' };
      const result = convertFieldsToVariableFields(fields, meta);
      expect(result.map((r) => r.name)).toStrictEqual(['text', 'value', 'id', 'display_name', 'category']);
    });
    it('should handle meta with non-existent field names', () => {
      const fields = [field('id'), field('name')];
      const meta: SQLQueryMeta = { textField: 'non_existent_field', valueField: 'also_non_existent' };
      const result = convertFieldsToVariableFields(fields, meta);
      expect(result.map((r) => r.name)).toStrictEqual(['text', 'value', 'id', 'name']);
      expect(result[0]).toStrictEqual({ ...fields[0], name: 'text' });
      expect(result[1]).toStrictEqual({ ...fields[0], name: 'value' });
    });
    it('should handle partial meta (only textField)', () => {
      const fields = [field('id'), field('label'), field('description')];
      const meta: SQLQueryMeta = { textField: 'label' };
      const result = convertFieldsToVariableFields(fields, meta);
      expect(result.map((r) => r.name)).toStrictEqual(['text', 'value', 'id', 'label', 'description']);
    });
    it('should handle partial meta (only valueField)', () => {
      const fields = [field('name'), field('id', FieldType.number), field('type')];
      const meta: SQLQueryMeta = { valueField: 'id' };
      const result = convertFieldsToVariableFields(fields, meta);
      expect(result.map((r) => r.name)).toStrictEqual(['text', 'value', 'name', 'id', 'type']);
    });
    it('should preserve field types and configurations', () => {
      const fields = [
        { name: 'id', type: FieldType.number, config: { unit: 'short', displayName: 'ID' }, values: [1, 2, 3] },
        { name: 'name', type: FieldType.string, config: { displayName: 'Name' }, values: ['A', 'B', 'C'] },
      ];
      const meta: SQLQueryMeta = { textField: 'name', valueField: 'id' };
      const result = convertFieldsToVariableFields(fields, meta);
      expect(result[0]).toStrictEqual({
        name: 'text',
        type: FieldType.string,
        config: { displayName: 'Name' },
        values: ['A', 'B', 'C'],
      });
      expect(result[1]).toStrictEqual({
        name: 'value',
        type: FieldType.number,
        config: { unit: 'short', displayName: 'ID' },
        values: [1, 2, 3],
      });
    });
  });
  describe('when __text or __value fields present', () => {
    it('should handle fields with __text and __value names', () => {
      const fields = [field('__text'), field('__value'), field('other_field')];
      expect(convertFieldsToVariableFields(fields).map((r) => r.name)).toStrictEqual(['text', 'value', 'other_field']);
    });
    describe('should handle as legacy support', () => {
      it('should handle fields with only __text', () => {
        const fields = [field('__text'), field('other_field')];
        expect(convertFieldsToVariableFields(fields).map((r) => r.name)).toStrictEqual(['text', 'value']);
      });
      it('should handle fields with only __value', () => {
        const fields = [field('__value'), field('other_field')];
        expect(convertFieldsToVariableFields(fields).map((r) => r.name)).toStrictEqual(['text', 'value']);
      });
    });
  });
  describe('legacy support', () => {
    it('should combine all fields when no __text or __value present and no meta field present', () => {
      const fields = [
        field('id', FieldType.string, ['A', 'B', 'C']),
        field('name', FieldType.string, ['D', 'D']),
        field('category', FieldType.string, ['F', 'G', 'H']),
      ];
      let out = convertFieldsToVariableFields(fields);
      expect(out.map((r) => r.name)).toStrictEqual(['text', 'value']);
      expect(out[0].values.length).toStrictEqual(7);
    });
    it('should not include duplicate "value" or "text" fields in otherFields', () => {
      const fields = [field('value'), field('text'), field('other')];
      expect(convertFieldsToVariableFields(fields).map((r) => r.name)).toStrictEqual(['text', 'value']);
    });
  });
});

describe('updateFrame', () => {
  it('should update frame length to match deduplicated values in legacy scenario', () => {
    const inputFrame: DataFrame = {
      name: 'test',
      length: 6,
      fields: [field('id', FieldType.string, ['A', 'B', 'A', 'C', 'B', 'D'])],
    };
    const result = updateFrame(inputFrame);
    expect(result.length).toBe(4);
    expect(result.fields[0].values).toEqual(['A', 'B', 'C', 'D']);
  });

  it('should update frame length when multiple fields have duplicates across them', () => {
    const inputFrame: DataFrame = {
      name: 'test',
      length: 9,
      fields: [
        field('id', FieldType.string, ['A', 'B', 'C']),
        field('name', FieldType.string, ['D', 'D']),
        field('category', FieldType.string, ['F', 'G', 'H']),
      ],
    };
    const result = updateFrame(inputFrame);
    expect(result.length).toBe(7);
    expect(result.fields[0].values).toEqual(['A', 'B', 'C', 'D', 'F', 'G', 'H']);
  });

  it('should update frame length with meta fields', () => {
    const inputFrame: DataFrame = {
      name: 'test',
      length: 3,
      fields: [
        field('display_name', FieldType.string, ['Alice', 'Bob', 'Charlie']),
        field('id', FieldType.number, [1, 2, 3]),
      ],
    };
    const result = updateFrame(inputFrame, { textField: 'display_name', valueField: 'id' });
    expect(result.length).toBe(3);
    expect(result.fields[0].name).toBe('text');
    expect(result.fields[1].name).toBe('value');
  });

  it('should update frame length with __text and __value fields', () => {
    const inputFrame: DataFrame = {
      name: 'test',
      length: 2,
      fields: [field('__text', FieldType.string, ['a', 'b']), field('__value', FieldType.string, ['1', '2'])],
    };
    const result = updateFrame(inputFrame);
    expect(result.length).toBe(2);
    expect(result.fields[0].name).toBe('text');
    expect(result.fields[1].name).toBe('value');
  });

  it('should return empty text and value fields when the query returns no fields', () => {
    const inputFrame: DataFrame = {
      name: 'test',
      length: 0,
      fields: [],
    };
    const result = updateFrame(inputFrame);
    expect(result.length).toBe(0);
    expect(result.fields).toEqual([
      { name: 'text', type: FieldType.string, config: {}, values: [] },
      { name: 'value', type: FieldType.string, config: {}, values: [] },
    ]);
  });
});

describe('SQLVariableSupport.query', () => {
  const searchQuery = "select job_id from job_table where job_id like '$__searchFilter'";
  const resultFrame: DataFrame = {
    name: 'result',
    length: 1,
    fields: [field('job_id', FieldType.string, ['job-1'])],
  };

  const setup = (frame: DataFrame = resultFrame) => {
    const query = jest.fn().mockReturnValue(of({ data: [frame] }));
    const datasource = { query } as unknown as SqlDatasource;
    return { query, support: new SQLVariableSupport(datasource) };
  };

  const makeRequest = (target: SQLQuery | string, scopedVars: ScopedVars = {}): DataQueryRequest<SQLQuery> => ({
    app: CoreApp.Dashboard,
    requestId: 'variable-query',
    timezone: 'utc',
    range: getDefaultTimeRange(),
    interval: '',
    intervalMs: 0,
    // Custom query runners can pass the stored variable query through as a raw SQL string.
    targets: [target as SQLQuery],
    scopedVars,
    startTime: 0,
  });

  it('defaults $__searchFilter to % when the request has no search text', async () => {
    const { query, support } = setup();
    await lastValueFrom(support.query(makeRequest({ refId: 'A', rawSql: searchQuery, format: QueryFormat.Table })));

    expect(query).toHaveBeenCalledTimes(1);
    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: '%', text: '' });
  });

  it('appends % to typed $__searchFilter text from Scenes scopedVars', async () => {
    const { query, support } = setup();
    await lastValueFrom(
      support.query(
        makeRequest(
          { refId: 'A', rawSql: searchQuery, format: QueryFormat.Table },
          { __searchFilter: { value: 'job-1', text: 'job-1' } }
        )
      )
    );

    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: 'job-1%', text: '' });
  });

  it('appends % to typed searchFilter from the legacy dashboard runner', async () => {
    const { query, support } = setup();
    await lastValueFrom(
      support.query(
        makeRequest(
          { refId: 'A', rawSql: searchQuery, format: QueryFormat.Table },
          { searchFilter: { value: 'abc', text: 'abc' } }
        )
      )
    );

    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: 'abc%', text: '' });
  });

  it('defaults $__searchFilter to % when searchFilter is an empty string', async () => {
    const { query, support } = setup();
    await lastValueFrom(
      support.query(
        makeRequest(
          { refId: 'A', rawSql: searchQuery, format: QueryFormat.Table },
          { __searchFilter: { value: '', text: '' } }
        )
      )
    );

    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: '%', text: '' });
  });

  it('defaults $__searchFilter to % for a raw SQL string target', async () => {
    const { query, support } = setup();
    await lastValueFrom(support.query(makeRequest(searchQuery)));

    expect(query.mock.calls[0][0].targets[0].rawSql).toBe(searchQuery);
    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: '%', text: '' });
  });

  it('leaves scopedVars unchanged when the query does not use $__searchFilter', async () => {
    const { query, support } = setup();
    const scopedVars: ScopedVars = { hostname: { value: 'db-1', text: 'db-1' } };
    await lastValueFrom(
      support.query(makeRequest({ refId: 'A', rawSql: 'select id from hosts', format: QueryFormat.Table }, scopedVars))
    );

    expect(query.mock.calls[0][0].scopedVars).toEqual(scopedVars);
    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toBeUndefined();
  });

  it('does not mutate the caller scopedVars object', async () => {
    const { query, support } = setup();
    const scopedVars: ScopedVars = {
      hostname: { value: 'db-1', text: 'db-1' },
      __searchFilter: { value: 'job', text: 'job' },
    };
    const original = structuredClone(scopedVars);

    await lastValueFrom(
      support.query(makeRequest({ refId: 'A', rawSql: searchQuery, format: QueryFormat.Table }, scopedVars))
    );

    expect(scopedVars).toEqual(original);
    expect(query.mock.calls[0][0].scopedVars).not.toBe(scopedVars);
    expect(query.mock.calls[0][0].scopedVars.hostname).toEqual({ value: 'db-1', text: 'db-1' });
    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: 'job%', text: '' });
  });

  it('defaults $__searchFilter to % when scopedVars is undefined', async () => {
    const { query, support } = setup();
    const request = makeRequest({ refId: 'A', rawSql: searchQuery, format: QueryFormat.Table });
    // DataQueryRequest types scopedVars as required, but variable editors can omit it.
    request.scopedVars = undefined as unknown as ScopedVars;

    await lastValueFrom(support.query(request));

    expect(query.mock.calls[0][0].scopedVars.__searchFilter).toEqual({ value: '%', text: '' });
  });

  it('returns empty variable fields when the SQL query returns no rows', async () => {
    const { support } = setup({ name: 'empty', length: 0, fields: [] });
    const response = await lastValueFrom(
      support.query(makeRequest({ refId: 'A', rawSql: searchQuery, format: QueryFormat.Table }))
    );

    expect(response.data[0].fields).toEqual([
      { name: 'text', type: FieldType.string, config: {}, values: [] },
      { name: 'value', type: FieldType.string, config: {}, values: [] },
    ]);
    expect(response.data[0].length).toBe(0);
  });

  it('preserves the query error when an empty frame is returned with an error', async () => {
    const query = jest.fn().mockReturnValue(
      of({
        data: [{ name: 'empty', length: 0, fields: [] }],
        error: { message: 'db query error' },
      })
    );
    const support = new SQLVariableSupport({ query } as unknown as SqlDatasource);
    const response = await lastValueFrom(
      support.query(makeRequest({ refId: 'A', rawSql: searchQuery, format: QueryFormat.Table }))
    );

    expect(response.error).toEqual({ message: 'db query error' });
    expect(response.data[0].fields).toEqual([
      { name: 'text', type: FieldType.string, config: {}, values: [] },
      { name: 'value', type: FieldType.string, config: {}, values: [] },
    ]);
  });
});
