import { lastValueFrom } from 'rxjs';

import { toDataFrame } from '../../dataframe/processDataFrame';
import { getFieldDisplayName } from '../../field/fieldState';
import { FieldType } from '../../types/dataFrame';
import { mockTransformationsRegistry } from '../../utils/tests/mockTransformationsRegistry';
import { ValueMatcherID } from '../matchers/ids';
import { transformDataFrame } from '../transformDataFrame';

import {
  filterByValueTransformer,
  FilterByValueMatch,
  FilterByValueType,
  type FilterByValueConfig,
  type FilterByValueFilter,
} from './filterByValue';
import { DataTransformerID } from './ids';

mockTransformationsRegistry([filterByValueTransformer]);

// Two joined columns that share a name and labels, as Group by and then Join by field leave them.
const joined = (displayName?: string) =>
  toDataFrame({
    fields: [
      { name: 'record_key', type: FieldType.string, values: ['k1', 'k2', 'k3'] },
      { name: 'category', type: FieldType.string, values: ['alpha', 'alpha', 'gamma'], config: { displayName } },
      { name: 'category', type: FieldType.string, values: ['beta', 'gamma', 'beta'], config: { displayName } },
    ],
  });

const equal = (value: string, reference: Omit<FilterByValueFilter, 'config'>): FilterByValueConfig => ({
  id: DataTransformerID.filterByValue,
  options: {
    type: FilterByValueType.include,
    match: FilterByValueMatch.all,
    missingField: 'ignore',
    filters: [{ ...reference, config: { id: ValueMatcherID.equal, options: { value } } }],
  },
});

const keys = async (config: FilterByValueConfig, frame = joined()) => {
  const [output] = await lastValueFrom(transformDataFrame([config], [frame]));
  return output.fields[0].values;
};

describe('FilterByValue transformer with fields that share a name', () => {
  const category = { name: 'category' };

  it('filters the field its unique id picks out', async () => {
    const frame = joined();
    expect(frame.fields.slice(1).map((field) => getFieldDisplayName(field, frame))).toEqual([
      'category 1',
      'category 2',
    ]);
    expect(await keys(equal('beta', { fieldName: 'category 2', field: category, fieldId: 'category 2' }))).toEqual([
      'k1',
      'k3',
    ]);
    expect(await keys(equal('alpha', { fieldName: 'category 1', field: category, fieldId: 'category 1' }))).toEqual([
      'k1',
      'k2',
    ]);
  });

  it('tells apart fields that share a display name too', async () => {
    const reference = { fieldName: 'Category', field: category, fieldId: 'Category [2]' };
    expect(await keys(equal('gamma', reference), joined('Category'))).toEqual(['k2']);
  });

  it('leaves the frame alone when the id names no field with that name and labels', async () => {
    expect(await keys(equal('alpha', { fieldName: 'category', field: category, fieldId: 'category' }))).toEqual([
      'k1',
      'k2',
      'k3',
    ]);
    expect(await keys(equal('k1', { fieldName: 'x', field: category, fieldId: 'record_key' }))).toEqual([
      'k1',
      'k2',
      'k3',
    ]);
  });

  it('resolves saved filters without an id as before', async () => {
    // Name and labels pick the first field that has them, a display name the last.
    expect(await keys(equal('gamma', { fieldName: 'category 2', field: category }))).toEqual(['k3']);
    expect(await keys(equal('gamma', { fieldName: 'category 2' }))).toEqual(['k2']);
  });

  it('leaves the unique ids cached on the input fields alone', async () => {
    const frame = joined();
    await keys(equal('beta', { fieldName: 'category 2', field: category, fieldId: 'category 2' }), frame);
    expect(frame.fields.map((field) => field.state?.uniqueId)).toEqual([undefined, undefined, undefined]);
  });
});
