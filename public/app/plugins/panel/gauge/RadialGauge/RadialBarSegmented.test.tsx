import { render } from '@testing-library/react';
import { type ComponentProps } from 'react';

import { createTheme, type FieldDisplay } from '@grafana/data';

import { RadialBarSegmented } from './RadialBarSegmented';
import { calculateDimensions } from './utils';

let mockIsSafari = false;

jest.mock('./utils', () => ({
  ...jest.requireActual('./utils'),
  get IS_SAFARI() {
    return mockIsSafari;
  },
}));

const theme = createTheme();
const gradient = [
  { color: '#00ff00', percent: 0 },
  { color: '#ff0000', percent: 1 },
];

// 10 segments from 0 to 100, with the value at 75: 8 filled (5 green, 3 red) and 2 unfilled
function setup(overrides: Partial<ComponentProps<typeof RadialBarSegmented>> = {}) {
  const fieldDisplay: FieldDisplay = {
    name: 'A',
    field: { min: 0, max: 100 },
    display: { numeric: 75, text: '75', percent: 0.75, color: 'red' },
    displayProcessor: (value) => ({
      numeric: Number(value),
      text: `${value}`,
      color: Number(value) < 50 ? 'green' : 'red',
    }),
    hasLinks: false,
  };

  const { container } = render(
    <svg>
      <RadialBarSegmented
        fieldDisplay={fieldDisplay}
        dimensions={calculateDimensions(300, 300, 360, false, false, 0.5, 0)}
        angleRange={360}
        startAngle={0}
        startValueAngle={0}
        endValueAngle={270}
        segmentCount={10}
        segmentSpacing={0.3}
        shape="circle"
        {...overrides}
      />
    </svg>
  );

  return {
    container,
    paths: Array.from(container.querySelectorAll('path'), (path) => ({
      stroke: path.getAttribute('stroke'),
      segments: path.getAttribute('d')?.match(/M /g)?.length,
    })),
  };
}

describe('RadialBarSegmented', () => {
  beforeEach(() => {
    mockIsSafari = false;
  });

  it('draws the segments of each color as one path', () => {
    const { paths } = setup();

    expect(paths).toEqual([
      { stroke: 'green', segments: 5 },
      { stroke: 'red', segments: 3 },
      { stroke: theme.colors.border.medium, segments: 2 },
    ]);
  });

  it('starts from the neutral value', () => {
    const { paths } = setup({ startValueAngle: 180, endValueAngle: 90 });

    expect(paths).toEqual([
      { stroke: theme.colors.border.medium, segments: 7 },
      { stroke: 'red', segments: 3 },
    ]);
  });

  it('draws all filled segments with a single mask and gradient', () => {
    const { container, paths } = setup({ gradient });

    expect(container.querySelectorAll('mask')).toHaveLength(1);
    expect(container.querySelectorAll('foreignObject')).toHaveLength(1);
    expect(paths).toEqual([
      { stroke: theme.colors.border.medium, segments: 2 },
      { stroke: 'white', segments: 8 },
    ]);
  });

  it.each([
    { description: 'solid colors', props: {}, filters: 1 },
    { description: 'a gradient', props: { gradient }, filters: 2 },
  ])('shares the glow filter between segments with $description', ({ props, filters }) => {
    const { container } = setup({ ...props, glowFilter: 'url(#glow)' });

    expect(container.querySelectorAll('[filter="url(#glow)"]')).toHaveLength(filters);
  });

  describe('in Safari', () => {
    beforeEach(() => {
      mockIsSafari = true;
    });

    it('applies the glow to each solid segment', () => {
      const { container, paths } = setup({ glowFilter: 'url(#glow)' });

      expect(container.querySelectorAll('[filter="url(#glow)"]')).toHaveLength(10);
      expect(paths.map(({ segments }) => segments)).toEqual(Array(10).fill(1));
    });

    it('draws the gradient once and without a glow', () => {
      const { container } = setup({ gradient, glowFilter: 'url(#glow)' });

      expect(container.querySelectorAll('mask')).toHaveLength(1);
      // only the two unfilled segments glow
      expect(container.querySelectorAll('[filter="url(#glow)"]')).toHaveLength(2);
    });
  });
});
