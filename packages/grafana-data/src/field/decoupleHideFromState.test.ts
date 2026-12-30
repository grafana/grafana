import { toDataFrame } from '../dataframe/processDataFrame';
import { FieldMatcherID } from '../transformations/matchers/ids';
import { FieldType } from '../types/dataFrame';
import { type FieldConfigSource, type SystemConfigOverrideRule } from '../types/fieldOverrides';

import { decoupleHideFromState } from './decoupleHideFromState';

describe('decoupleHideFromState', () => {
  it('should not throw an error for fields with no "custom" in config', () => {
    const frame = toDataFrame({
      fields: [{ name: 'Field 1', config: {} }],
    });

    expect(frame.fields[0].state?.hideFrom).toBeUndefined();

    decoupleHideFromState([frame], {
      defaults: {},
      overrides: [],
    });

    expect(frame.fields[0].state?.hideFrom).not.toBeUndefined();
  });

  it('should keep the ad hoc hidden state when run again on the same fields', () => {
    const frame = toDataFrame({
      fields: [
        { name: 'x', type: FieldType.string, values: ['a', 'b'] },
        { name: 'A', type: FieldType.number, values: [1, 2], config: { custom: { hideFrom: { viz: true } } } },
        { name: 'B', type: FieldType.number, values: [3, 4] },
      ],
    });
    const hideSeriesOverride: SystemConfigOverrideRule = {
      __systemRef: 'hideSeriesFrom',
      matcher: { id: FieldMatcherID.byNames, options: { mode: 'exclude', names: ['B'], prefix: 'All except:' } },
      properties: [{ id: 'custom.hideFrom', value: { viz: true, legend: false, tooltip: false } }],
    };
    const fieldConfig: FieldConfigSource = { defaults: {}, overrides: [hideSeriesOverride] };

    decoupleHideFromState([frame], fieldConfig);
    decoupleHideFromState([frame], fieldConfig);

    expect(frame.fields[1].state?.hideFrom?.viz).toBe(true);
    expect(frame.fields[2].state?.hideFrom?.viz).toBeFalsy();
    expect(frame.fields[1].config.custom.hideFrom.viz).toBe(false);
  });

  it.each([
    ['unknown matcher id', { id: 'byNamePattern', options: 'A' }],
    ['invalid matcher options', { id: FieldMatcherID.byNames, options: undefined }],
  ])('skips an override with an %s', (_, matcher) => {
    const frame = toDataFrame({
      fields: [{ name: 'A', type: FieldType.number, values: [1] }],
    });
    const fieldConfig: FieldConfigSource = {
      defaults: {},
      overrides: [{ matcher, properties: [{ id: 'custom.hideFrom', value: { viz: true } }] }],
    };

    decoupleHideFromState([frame], fieldConfig);

    expect(frame.fields[0].config.custom.hideFrom.viz).toBe(false);
  });
});
