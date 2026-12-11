import { createDataFrame, FieldMatcherID, type FieldConfigSource, FieldType } from '@grafana/data';
import { SeriesVisibilityChangeMode } from '@grafana/ui';

import { isHideSeriesOverride, seriesVisibilityConfigFactory } from './SeriesVisibilityConfigFactory';

const data = [
  createDataFrame({
    fields: [
      { name: 'Time', type: FieldType.time, values: [1, 2, 3] },
      { name: 'Number1', type: FieldType.number, values: [10, 20, 15] },
      { name: 'Number2', type: FieldType.number, values: [50, 45, 55] },
      { name: 'Boolean1', type: FieldType.boolean, values: [true, false, true] },
      { name: 'Enum1', type: FieldType.enum, values: [0, 1, 0] },
    ],
  }),
];

const emptyFieldConfig: FieldConfigSource = { defaults: {}, overrides: [] };

function visibleSeriesNames(fieldConfig: FieldConfigSource): string[] | undefined {
  return fieldConfig.overrides.find(isHideSeriesOverride)?.matcher.options.names;
}

describe('seriesVisibilityConfigFactory', () => {
  it('hides only the clicked numeric series when appending with no series isolated', () => {
    const result = seriesVisibilityConfigFactory(
      'Number1',
      SeriesVisibilityChangeMode.AppendToSelection,
      emptyFieldConfig,
      data
    );

    expect(visibleSeriesNames(result)).toEqual(['Number2', 'Boolean1', 'Enum1']);
  });

  it('keeps boolean and enum series hidden when appending a numeric series to an isolated one', () => {
    const isolated = seriesVisibilityConfigFactory(
      'Number1',
      SeriesVisibilityChangeMode.ToggleSelection,
      emptyFieldConfig,
      data
    );
    const result = seriesVisibilityConfigFactory(
      'Number2',
      SeriesVisibilityChangeMode.AppendToSelection,
      isolated,
      data
    );

    expect(visibleSeriesNames(result)).toEqual(['Number1', 'Number2']);
  });

  it('leaves a boolean series hidden from the legend visible in the graph when isolating another series', () => {
    const fieldConfig: FieldConfigSource = {
      defaults: {},
      overrides: [
        {
          matcher: { id: FieldMatcherID.byName, options: 'Boolean1' },
          properties: [{ id: 'custom.hideFrom', value: { legend: true, viz: false, tooltip: false } }],
        },
      ],
    };

    const result = seriesVisibilityConfigFactory(
      'Number1',
      SeriesVisibilityChangeMode.ToggleSelection,
      fieldConfig,
      data
    );

    expect(visibleSeriesNames(result)).toEqual(['Number1', 'Boolean1']);
  });
});
