import { type TargetFilter } from '../telemetry/mapEntityToFilters';

import { selectorText } from './selectorText';

const filter = (
  key: string,
  value: string,
  operator: TargetFilter['operator'] = '=',
  kind: TargetFilter['kind'] = 'label'
) => ({ key, value, operator, kind }) satisfies TargetFilter;

describe('selectorText', () => {
  it('writes each filter with its operator and joins them with a comma', () => {
    expect(
      selectorText([
        filter('job', 'shop/banking'),
        filter('service', '|banking', '=~'),
        filter('pod', 'x', '!=', 'field'),
      ])
    ).toBe('job="shop/banking", service=~"|banking", pod!="x"');
  });

  it('keeps a quote or a slash in a value as it is', () => {
    expect(selectorText([filter('a', 'x/"y"')])).toBe('a="x/"y""');
  });

  it('is empty for no filters', () => {
    expect(selectorText([])).toBe('');
  });
});
