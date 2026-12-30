import { BigValueTextMode } from '@grafana/schema';

import { isColorOnly, isNameOnly, mapLegacyTextMode, resolveLabel } from './label';
import { type StatV2Options } from './types';

const replace = (v: string) => v.replace('$host', 'web-1');

describe('label', () => {
  it.each([
    ['auto', true],
    ['value_and_name', true],
    ['name', true],
    ['value', false],
    ['none', false],
    [undefined, true],
  ])('maps the v1 text mode %s to showLabel %s', (textMode, expected) => {
    expect(mapLegacyTextMode(textMode)).toBe(expected);
  });

  it('uses the name from the data by default', () => {
    expect(resolveLabel({}, 'cpu', replace)).toBe('cpu');
  });

  it('uses custom text with variables replaced', () => {
    expect(resolveLabel({ labelText: 'CPU on $host' }, 'cpu', replace)).toBe('CPU on web-1');
  });

  it('falls back to the data name for blank custom text', () => {
    expect(resolveLabel({ labelText: '  ' }, 'cpu', replace)).toBe('cpu');
  });

  it('hides the label when showLabel is off, whatever the text', () => {
    expect(resolveLabel({ showLabel: false, labelText: 'x' }, 'cpu', replace)).toBeUndefined();
  });

  it('follows a legacy text mode until showLabel is saved', () => {
    expect(resolveLabel({ textMode: 'value' as never }, 'cpu', replace)).toBeUndefined();
    expect(resolveLabel({ textMode: 'value' as never, showLabel: true }, 'cpu', replace)).toBe('cpu');
  });

  it.each<{ options: Partial<StatV2Options>; expected: boolean }>([
    { options: { textMode: BigValueTextMode.None }, expected: true },
    { options: { textMode: BigValueTextMode.None, showLabel: true }, expected: false },
    { options: { textMode: BigValueTextMode.None, showValue: true }, expected: false },
    { options: { textMode: BigValueTextMode.Value, showLabel: false }, expected: false },
    { options: {}, expected: false },
  ])('tells whether $options shows only the color: $expected', ({ options, expected }) => {
    expect(isColorOnly(options)).toBe(expected);
  });

  it.each<{ options: Partial<StatV2Options>; expected: boolean }>([
    { options: { textMode: BigValueTextMode.Name }, expected: true },
    { options: { textMode: BigValueTextMode.Name, showLabel: true, showValue: false }, expected: true },
    { options: { textMode: BigValueTextMode.Name, showValue: true }, expected: false },
    { options: { textMode: BigValueTextMode.Name, showLabel: false }, expected: false },
    { options: { textMode: BigValueTextMode.ValueAndName, showValue: false }, expected: false },
    { options: {}, expected: false },
  ])('tells whether $options shows only the name: $expected', ({ options, expected }) => {
    expect(isNameOnly(options)).toBe(expected);
  });
});
