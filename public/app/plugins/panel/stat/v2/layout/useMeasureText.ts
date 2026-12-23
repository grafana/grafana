import { useEffect, useState } from 'react';

import { MEASURE_FONT_FAMILY } from '../fonts';

export type MeasureText = (text: string) => number;

function createMeasureText(): MeasureText {
  const context = document.createElement('canvas').getContext('2d')!;
  context.font = `100px ${MEASURE_FONT_FAMILY}`;
  return (text) => context.measureText(text).width / 100;
}

export function useMeasureText(): MeasureText {
  const [measureText, setMeasureText] = useState(createMeasureText);

  useEffect(() => {
    const onFontsLoaded = () => setMeasureText(createMeasureText);
    document.fonts.addEventListener?.('loadingdone', onFontsLoaded);
    return () => document.fonts.removeEventListener?.('loadingdone', onFontsLoaded);
  }, []);

  return measureText;
}
