import { type CSSProperties } from 'react';

import { createTheme, FieldType } from '@grafana/data';
import { PercentChangeColorMode } from '@grafana/schema';

import {
  buildLayout,
  getPercentChangeColor,
  StackedWithChartLayout,
  StackedWithNoChartLayout,
  WideWithChartLayout,
} from './BigValueLayout';
import {
  type Props,
  BigValueColorMode,
  BigValueGraphMode,
  BigValueJustifyMode,
  BigValueTextMode,
} from './BigValueTypes';

// jest-canvas-mock reports 1px per character; give `0` a realistic width so the `ch` gap is measurable
jest.mock('../../utils/measureText', () => {
  const actual = jest.requireActual('../../utils/measureText');
  return {
    ...actual,
    measureText: (text: string, fontSize: number, fontWeight?: number) =>
      text === '0' ? { width: fontSize * 0.57 } : actual.measureText(text, fontSize, fontWeight),
  };
});

function getProps(propOverrides?: Partial<Props>): Props {
  const props: Props = {
    colorMode: BigValueColorMode.Background,
    graphMode: BigValueGraphMode.Area,
    height: 300,
    width: 300,
    value: {
      text: '25',
      numeric: 25,
    },
    sparkline: {
      y: {
        name: '',
        values: [1, 2, 3, 4, 3],
        type: FieldType.number,
        config: {},
      },
    },
    count: 1,
    theme: createTheme(),
  };

  Object.assign(props, propOverrides);
  return props;
}

const valueStyles: CSSProperties = {
  color: 'purple',
};

describe('BigValueLayout', () => {
  describe('buildLayout', () => {
    it('should auto select to stacked layout', () => {
      const layout = buildLayout(
        getProps({
          width: 300,
          height: 300,
        })
      );
      expect(layout).toBeInstanceOf(StackedWithChartLayout);
    });

    it('should not include title height when count is 1 and title is auto hidden', () => {
      const layout = buildLayout(
        getProps({
          value: {
            text: '25',
            title: '10',
            numeric: 25,
          },
          sparkline: undefined,
          textMode: BigValueTextMode.Auto,
          count: 1,
        })
      );
      expect(layout.titleFontSize).toBe(0);
    });

    it('should not use chart layout if only one sparkline point', () => {
      const layout = buildLayout(
        getProps({
          value: {
            text: '25',
            title: '10',
            numeric: 25,
          },
          sparkline: {
            y: {
              name: '',
              values: [1],
              type: FieldType.number,
              config: {},
            },
          },
        })
      );
      expect(layout).toBeInstanceOf(StackedWithNoChartLayout);
    });

    it('should auto select to wide layout', () => {
      const layout = buildLayout(
        getProps({
          width: 300,
          height: 100,
        })
      );
      expect(layout).toBeInstanceOf(WideWithChartLayout);
    });

    it('keeps a 15px value on a 2-row stat', () => {
      const layout = buildLayout(
        getProps({
          width: 150,
          height: 26,
          sparkline: undefined,
          value: { text: '25', numeric: 25 },
        })
      );

      expect(layout.panelPadding).toBe(4);
      expect(layout.valueFontSize).toBe(15);
    });

    it('keeps the usual padding when the panel has room', () => {
      const short = buildLayout(getProps({ width: 300, height: 80, sparkline: undefined }));
      const tall = buildLayout(getProps({ width: 300, height: 200, sparkline: undefined }));

      expect(short.panelPadding).toBe(8);
      expect(tall.panelPadding).toBe(12);
    });

    it.each([
      ['wide layout', {}],
      ['non-wide layout', { disableWideLayout: true }],
    ])('should shrink the value if percent change is shown for %s', (_, propsOverride) => {
      const baseProps: Partial<Props> = {
        width: 300,
        height: 100,
        sparkline: undefined,
        alignmentFactors: {
          text: '1000',
          title: '12',
        },
        ...propsOverride,
      };
      const layout = buildLayout(getProps(baseProps));
      const layoutWithPercentChange = buildLayout(
        getProps({ ...baseProps, value: { text: '25', numeric: 25, percentChange: 20 } })
      );

      expect(layoutWithPercentChange.valueFontSize).toBeLessThan(layout.valueFontSize);
    });
  });

  describe('panel vertical alignment', () => {
    it.each([
      ['wide layout', { width: 400, height: 30 }],
      ['stacked layout', { width: 60, height: 30 }],
    ])('centers and clips fixed-size text that is taller than the %s so it does not overflow upwards', (_, size) => {
      const layout = buildLayout(getProps({ ...size, sparkline: undefined, text: { valueSize: 30 } }));

      expect(layout.getPanelStyles()).toMatchObject({ alignItems: 'center', overflow: 'hidden' });
    });

    it.each([
      ['wide layout', { width: 400, height: 60 }],
      ['stacked layout', { width: 100, height: 100 }],
    ])('safely centers text that fits in the %s without clipping unexpected overflow', (_, size) => {
      const styles = buildLayout(getProps({ ...size, sparkline: undefined })).getPanelStyles();

      expect(styles.alignItems).toBe('safe center');
      expect(styles.overflow).toBeUndefined();
    });

    it('keeps the start of the value visible horizontally in the stacked chart layout when fixed text is too tall', () => {
      const layout = buildLayout(getProps({ width: 150, height: 150, text: { valueSize: 200 } }));
      const styles = layout.getPanelStyles();

      expect(layout).toBeInstanceOf(StackedWithChartLayout);
      expect(styles).toMatchObject({ flexDirection: 'column', alignItems: 'safe center' });
      expect(styles.overflow).toBeUndefined();
    });

    describe('percent change', () => {
      const withPercentChange = { text: '25', numeric: 25, percentChange: 0 };
      const withoutPercentChange = { text: '25', numeric: 25 };

      it.each([
        ['wide layout', { width: 400, height: 60, text: { valueSize: 20, percentSize: 48 } }],
        ['stacked layout', { width: 100, height: 100, text: { valueSize: 40, percentSize: 40 } }],
      ])('centers when the percent change alone makes the text taller than the %s', (_, layoutProps) => {
        const props = { ...layoutProps, sparkline: undefined };
        const withPercent = buildLayout(getProps({ ...props, value: withPercentChange }));
        const withoutPercent = buildLayout(getProps({ ...props, value: withoutPercentChange }));

        expect(withPercent.getPanelStyles().alignItems).toBe('center');
        expect(withoutPercent.getPanelStyles().alignItems).toBe('safe center');
      });

      it('ignores the percent change when the panel is clickable, since it is not rendered', () => {
        const layout = buildLayout(
          getProps({
            width: 400,
            height: 60,
            sparkline: undefined,
            text: { valueSize: 20, percentSize: 48 },
            value: withPercentChange,
            onClick: jest.fn(),
          })
        );

        expect(layout.getPanelStyles().alignItems).toBe('safe center');
      });

      it('does not count the value height in text mode none, since only the percent change is shown', () => {
        const layout = buildLayout(
          getProps({
            width: 60,
            height: 70,
            sparkline: undefined,
            textMode: BigValueTextMode.None,
            value: withPercentChange,
          })
        );

        expect(layout).toBeInstanceOf(StackedWithNoChartLayout);
        expect(layout.getPanelStyles().alignItems).toBe('safe center');
      });
    });

    it.each([
      [66, 'center'],
      [72, 'safe center'],
    ])('includes the gap between stacked title and value (height %i)', (height, expected) => {
      const layout = buildLayout(
        getProps({
          width: 100,
          height,
          sparkline: undefined,
          justifyMode: BigValueJustifyMode.Center,
          textMode: BigValueTextMode.ValueAndName,
          value: { text: '25', numeric: 25, title: 'Load' },
          text: { valueSize: 20, titleSize: 20 },
        })
      );

      // title + value are 48px; the ~6px gap only fits in the taller panel
      expect(layout).toBeInstanceOf(StackedWithNoChartLayout);
      expect(layout.getPanelStyles().alignItems).toBe(expected);
    });
  });

  describe('percentChangeColor', () => {
    const theme = createTheme();
    const themeVisualizationColors = theme.visualization;
    const red = themeVisualizationColors.getColorByName('red');
    const green = themeVisualizationColors.getColorByName('green');
    it('standard negative should be red', () => {
      const percentChange = -10;
      const color = getPercentChangeColor(
        percentChange,
        PercentChangeColorMode.Standard,
        valueStyles,
        themeVisualizationColors
      );
      expect(color).toBe(red);
    });
    it('standard positive should be green', () => {
      const percentChange = 10;
      const color = getPercentChangeColor(
        percentChange,
        PercentChangeColorMode.Standard,
        valueStyles,
        themeVisualizationColors
      );
      expect(color).toBe(green);
    });
    it('inverted negative should be green', () => {
      const percentChange = -10;
      const color = getPercentChangeColor(
        percentChange,
        PercentChangeColorMode.Inverted,
        valueStyles,
        themeVisualizationColors
      );
      expect(color).toBe(green);
    });
    it('inverted positive should be red', () => {
      const percentChange = 10;
      const color = getPercentChangeColor(
        percentChange,
        PercentChangeColorMode.Inverted,
        valueStyles,
        themeVisualizationColors
      );
      expect(color).toBe(red);
    });
    it('same as value negative should be purple', () => {
      const percentChange = -10;
      const color = getPercentChangeColor(
        percentChange,
        PercentChangeColorMode.SameAsValue,
        valueStyles,
        themeVisualizationColors
      );
      expect(color).toBe('purple');
    });
    it('same as value positive should be purple', () => {
      const percentChange = 10;
      const color = getPercentChangeColor(
        percentChange,
        PercentChangeColorMode.SameAsValue,
        valueStyles,
        themeVisualizationColors
      );
      expect(color).toBe('purple');
    });
  });
});
