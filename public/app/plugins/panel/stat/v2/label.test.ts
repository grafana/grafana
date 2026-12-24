import { BigValueTextMode } from '@grafana/schema';

import { isNameOnly, mapLegacyTextMode, resolveLabel } from './label';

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

  it.each([
    [{ textMode: BigValueTextMode.Name }, true],
    [{ textMode: BigValueTextMode.Name, showLabel: true, showValue: false }, true],
    [{ textMode: BigValueTextMode.Name, showValue: true }, false],
    [{ textMode: BigValueTextMode.Name, showLabel: false }, false],
    [{ textMode: BigValueTextMode.ValueAndName, showValue: false }, false],
    [{}, false],
  ])('reads %j as name only: %s', (options, expected) => {
    expect(isNameOnly(options)).toBe(expected);
  });
});
