import { lastValueFrom } from 'rxjs';

import { toDataFrame } from '../../dataframe/processDataFrame';
import { getFieldDisplayName } from '../../field/fieldState';
import { type Field, FieldType } from '../../types/dataFrame';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';
import { ValueMatcherID } from '../matchers/ids';
import { transformDataFrame } from '../transformDataFrame';

import {
  filterByValueTransformer,
  FilterByValueMatch,
  FilterByValueType,
  type FilterByValueConfig,
  type FilterByValueFilter,
  resolveFilterField,
} from './filterByValue';
import { DataTransformerID } from './ids';

mockTransformationsRegistry([filterByValueTransformer]);

// Two joined columns that share a name and labels, as Group by and then Join by field leave them.
const joined = () =>
  toDataFrame({
    fields: [
      { name: 'record_key', type: FieldType.string, values: ['k1', 'k2', 'k3'] },
      { name: 'category', type: FieldType.string, values: ['alpha', 'alpha', 'gamma'] },
      { name: 'category', type: FieldType.string, values: ['beta', 'gamma', 'beta'] },
    ],
  });

const equal = (fieldName: string, value: string, field?: FilterByValueFilter['field']): FilterByValueConfig => ({
  id: DataTransformerID.filterByValue,
  options: {
    type: FilterByValueType.include,
    match: FilterByValueMatch.all,
    missingField: 'ignore',
    filters: [{ fieldName, field, config: { id: ValueMatcherID.equal, options: { value } } }],
  },
});

const keys = async (config: FilterByValueConfig) => {
  const [frame] = await lastValueFrom(transformDataFrame([config], [joined()]));
  return frame.fields[0].values;
};

describe('resolveFilterField', () => {
  const fields: Field[] = [
    { name: 'a', type: FieldType.string, config: {}, values: [], labels: { host: 'x' } },
    { name: 'a', type: FieldType.string, config: {}, values: [], labels: { host: 'y' } },
    { name: 'b', type: FieldType.string, config: { displayName: 'B one' }, values: [] },
    { name: 'b', type: FieldType.string, config: { displayName: 'B two' }, values: [] },
    { name: 'c', type: FieldType.string, config: { displayName: 'Same' }, values: [] },
    { name: 'c', type: FieldType.string, config: { displayName: 'Same' }, values: [] },
  ];
  const displayName = (field: Field) => field.config.displayName ?? field.name;

  it.each`
    filter                                                                   | index
    ${{ fieldName: 'ignored', field: { name: 'a', labels: { host: 'y' } } }} | ${1}
    ${{ fieldName: 'B two', field: { name: 'b' } }}                          | ${3}
    ${{ fieldName: 'B three', field: { name: 'b' } }}                        | ${-1}
    ${{ fieldName: 'Same', field: { name: 'c' } }}                           | ${-1}
    ${{ fieldName: 'x', field: { name: 'missing' } }}                        | ${-1}
    ${{ fieldName: 'Same' }}                                                 | ${5}
  `('resolves $filter to $index', ({ filter, index }) => {
    expect(resolveFilterField(fields, filter, displayName)).toBe(index);
  });
});

describe('FilterByValue transformer with fields that share a name', () => {
  it('filters the field the display name picks out', async () => {
    const frame = joined();
    expect(frame.fields.slice(1).map((field) => getFieldDisplayName(field, frame))).toEqual([
      'category 1',
      'category 2',
    ]);
    expect(await keys(equal('category 2', 'beta', { name: 'category' }))).toEqual(['k1', 'k3']);
    expect(await keys(equal('category 1', 'alpha', { name: 'category' }))).toEqual(['k1', 'k2']);
  });

  it('leaves the frame alone when the reference picks out no single field', async () => {
    expect(await keys(equal('category', 'alpha', { name: 'category' }))).toEqual(['k1', 'k2', 'k3']);
  });
});
