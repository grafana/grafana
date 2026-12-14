import { createDataFrame, type DataFrame, FieldType, type Labels } from '@grafana/data';

import { filterAnnotationsBySeriesVisibility } from './seriesVisibility';

const series = (labels: Labels, hidden = false): DataFrame =>
  createDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: [1000] },
      {
        name: 'value',
        type: FieldType.number,
        values: [1],
        labels,
        config: hidden ? { custom: { hideFrom: { viz: true } } } : {},
      },
    ],
  });

const annotations = (tags: Array<string[] | null>): DataFrame =>
  createDataFrame({
    fields: [
      { name: 'time', type: FieldType.time, values: tags.map((_, i) => 1000 + i) },
      { name: 'tags', type: FieldType.other, values: tags },
    ],
  });

const visibleTags = (frames: DataFrame[], annotationTags: Array<string[] | null>) =>
  filterAnnotationsBySeriesVisibility([annotations(annotationTags)], frames)![0].fields[1].values;

describe('filterAnnotationsBySeriesVisibility', () => {
  const isolatedA = [series({ pod: 'a', env: 'prod' }), series({ pod: 'b', env: 'prod' }, true)];

  it('returns the input untouched when no series is hidden', () => {
    const input = [annotations([['a'], ['b']])];

    expect(filterAnnotationsBySeriesVisibility(input, [series({ pod: 'a' }), series({ pod: 'b' })])).toBe(input);
  });

  it.each(['b', 'pod:b', 'pod=b'])('hides an annotation tagged "%s" when that series is hidden', (tag) => {
    expect(visibleTags(isolatedA, [['a'], [tag]])).toEqual([['a']]);
  });

  it('keeps annotations that do not refer to any series', () => {
    expect(visibleTags(isolatedA, [['deploy'], [], null, ['team:b']])).toEqual([['deploy'], [], null, ['team:b']]);
  });

  it('keeps annotations whose tags field is not an array', () => {
    const frame = annotations([['a']]);
    frame.fields[1].values = ['b', undefined];
    frame.length = 2;

    expect(filterAnnotationsBySeriesVisibility([frame], isolatedA)![0]).toBe(frame);
  });

  it('hides a hidden series annotation even if another tag matches a label shared with visible series', () => {
    expect(visibleTags(isolatedA, [['b', 'prod']])).toEqual([]);
  });

  it('keeps an annotation that names both a visible and a hidden series', () => {
    expect(visibleTags(isolatedA, [['a', 'b']])).toEqual([['a', 'b']]);
  });

  it('keeps links pointing at the original row', () => {
    const input = annotations([['b'], ['a']]);
    const getLinks = jest.fn(() => []);
    input.fields[0].getLinks = getLinks;

    const [result] = filterAnnotationsBySeriesVisibility([input], isolatedA)!;
    result.fields[0].getLinks!({ valueRowIndex: 0 });

    expect(result.length).toBe(1);
    expect(getLinks).toHaveBeenCalledWith({ valueRowIndex: 1 });
  });

  it('returns a fully hidden frame as empty', () => {
    const result = filterAnnotationsBySeriesVisibility([annotations([['b']]), annotations([['a']])], isolatedA)!;

    expect(result.map((frame) => frame.length)).toEqual([0, 1]);
  });

  it('leaves exemplar and xymark frames alone', () => {
    const exemplar = { ...annotations([['b']]), name: 'exemplar' };
    const xymark = { ...annotations([['b']]), name: 'xymark' };

    expect(filterAnnotationsBySeriesVisibility([exemplar, xymark], isolatedA)).toEqual([exemplar, xymark]);
  });
});
