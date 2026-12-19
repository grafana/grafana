import { createTheme, type FieldDisplay } from '@grafana/data';
import { PercentChangeColorMode } from '@grafana/schema';

import { getComparisonColor } from './comparisonLabels';

describe('getComparisonColor', () => {
  const theme = createTheme();
  const red = theme.visualization.getColorByName('red');
  const green = theme.visualization.getColorByName('green');
  const value = { display: { text: '1', numeric: 1, color: 'purple' } } as FieldDisplay;

  it.each([
    ['standard', PercentChangeColorMode.Standard, -10, red],
    ['standard', PercentChangeColorMode.Standard, 10, green],
    ['inverted', PercentChangeColorMode.Inverted, -10, green],
    ['inverted', PercentChangeColorMode.Inverted, 10, red],
    ['the default', undefined, 10, green],
  ])('uses the %s mode for a change of %d', (_name, mode, change, expected) => {
    expect(getComparisonColor(change, mode, value, theme)).toBe(expected);
  });

  it('uses the color of the value in the same as value mode', () => {
    expect(getComparisonColor(-10, PercentChangeColorMode.SameAsValue, value, theme)).toBe(
      theme.visualization.getColorByName('purple')
    );
  });

  it('falls back to the text color when the value has no color', () => {
    const noColor = { display: { text: '1', numeric: 1 } } as FieldDisplay;
    expect(getComparisonColor(-10, PercentChangeColorMode.SameAsValue, noColor, theme)).toBe(theme.colors.text.primary);
  });
});
