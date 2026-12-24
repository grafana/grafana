import { max, once, uniq } from 'lodash';
import { useLayoutEffect, useState } from 'react';

import { MEASURE_FONT_FAMILY } from '../fonts';

export type MeasureWidest = (texts: string[], fontFamily?: string) => number;

function createMeasureWidest(): MeasureWidest {
  const getContext = once(() => document.createElement('canvas').getContext('2d')!);
  return (texts, fontFamily = MEASURE_FONT_FAMILY) => {
    const context = getContext();
    context.font = `100px ${fontFamily}`;
    const shapes = uniq(texts.map((text) => text.replace(/\d/g, '0')));
    return (max(shapes.map((shape) => context.measureText(shape).width)) ?? 0) / 100;
  };
}

export function useMeasureWidest(): MeasureWidest {
  const [measureWidest, setMeasureWidest] = useState(createMeasureWidest);

  useLayoutEffect(() => {
    if (document.fonts.status === 'loading') {
      document.fonts.ready.then(() => setMeasureWidest(createMeasureWidest));
    }
  });

  return measureWidest;
}
