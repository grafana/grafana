import { uniq } from 'lodash';

import { type DataFrame, type Field, FieldType } from '@grafana/data';
import { EditorMode } from '@grafana/plugin-ui';

import { applyQueryDefaults } from './defaults';
import { type SQLQuery, type SQLVariableQuery, type SQLQueryMeta } from './types';

export const refId = 'SQLVariableQueryEditor-VariableQuery';

export const migrateVariableQuery = (rawQuery: string | SQLQuery): SQLVariableQuery => {
  if (typeof rawQuery !== 'string') {
    return {
      ...rawQuery,
      refId: rawQuery.refId || refId,
      query: rawQuery.rawSql || '',
    };
  }
  return {
    ...applyQueryDefaults({
      refId,
      rawSql: rawQuery,
      editorMode: rawQuery ? EditorMode.Code : EditorMode.Builder,
    }),
    query: rawQuery,
  };
};

export const updateFrame = (frame: DataFrame, meta?: SQLQueryMeta): DataFrame => {
  // SQL backends clear Fields when a query returns zero rows. Surface that as an
  // empty option list so variable refresh can succeed with no matches.
  if (!frame.fields?.length) {
    return {
      ...frame,
      length: 0,
      fields: [
        { name: 'text', type: FieldType.string, config: {}, values: [] },
        { name: 'value', type: FieldType.string, config: {}, values: [] },
      ],
    };
  }

  const fields = convertFieldsToVariableFields(frame.fields, meta);
  let length = fields.length > 0 ? fields[0].values.length : frame.length;
  return { ...frame, length, fields };
};

export const convertFieldsToVariableFields = (original_fields: Field[], meta?: SQLQueryMeta): Field[] => {
  // scenario 1 : If no fields found, throw error
  if (original_fields.length < 1) {
    throw new Error('at least one field expected for variable');
  }
  // scenario 2 : If meta field found, use and return ( at least one text field / value field exist / or first field )
  if (meta) {
    let tf = meta.textField ? original_fields.find((f) => f.name === meta.textField) : undefined;
    let vf = meta.valueField ? original_fields.find((f) => f.name === meta.valueField) : undefined;
    const textField = tf || vf || original_fields[0];
    const valueField = vf || tf || original_fields[0];
    const otherFields = original_fields.filter((f: Field) => f.name !== 'value' && f.name !== 'text');
    return [{ ...textField, name: 'text' }, { ...valueField, name: 'value' }, ...otherFields];
  }
  // scenario 3 : If both  __text field & __value field found
  let tf = original_fields.find((f) => f.name === '__text');
  let vf = original_fields.find((f) => f.name === '__value');
  if (tf && vf) {
    const otherFields = original_fields.filter((f: Field) => f.name !== '__text' && f.name !== '__value');
    return [
      { ...tf, name: 'text', values: tf.values.map((v) => '' + v) },
      { ...vf, name: 'value', values: vf.values.map((v) => '' + v) },
      ...otherFields,
    ];
  }
  // scenario 4 : fallback scenario / legacy scenario where return all fields into a single field.
  let values: string[] = [];
  for (const field of original_fields) {
    for (const value of field.values) {
      if (value !== null && value !== undefined) {
        values.push('' + value);
      }
    }
  }
  values = uniq(values);
  return [
    { name: 'text', type: FieldType.string, config: {}, values },
    { name: 'value', type: FieldType.string, config: {}, values },
  ];
};
