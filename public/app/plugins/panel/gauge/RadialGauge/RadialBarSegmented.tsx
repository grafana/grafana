import { memo } from 'react';

import { FALLBACK_COLOR, type FieldDisplay } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { useTheme2 } from '@grafana/ui';

import { RadialArcPath } from './RadialArcPath';
import { type RadialShape, type RadialGaugeDimensions, type GradientStop } from './types';
import {
  drawRadialArcPath,
  getAngleBetweenSegments,
  getFieldConfigMinMax,
  getFieldDisplayProcessor,
  getOptimalSegmentCount,
  getValuePercentageForValue,
  IS_SAFARI,
} from './utils';

export interface RadialBarSegmentedProps {
  fieldDisplay: FieldDisplay;
  dimensions: RadialGaugeDimensions;
  angleRange: number;
  startAngle: number;
  startValueAngle: number;
  endValueAngle: number;
  glowFilter?: string;
  segmentCount: number;
  segmentSpacing: number;
  shape: RadialShape;
  gradient?: GradientStop[];
}

export const RadialBarSegmented = memo(
  ({
    fieldDisplay,
    dimensions,
    startAngle,
    angleRange,
    glowFilter,
    gradient,
    segmentCount,
    segmentSpacing,
    shape,
    startValueAngle,
    endValueAngle,
  }: RadialBarSegmentedProps) => {
    const theme = useTheme2();
    const segmentCountAdjusted = getOptimalSegmentCount(dimensions, segmentSpacing, segmentCount, angleRange);
    const [min, max] = getFieldConfigMinMax(fieldDisplay);
    const angleBetweenSegments = getAngleBetweenSegments(segmentSpacing, segmentCount, angleRange);
    const segmentArcLengthDeg = angleRange / segmentCountAdjusted - angleBetweenSegments;
    const displayProcessor = getFieldDisplayProcessor(fieldDisplay);

    // Safari only filters the area an element covers, so there it is cheaper to blur many small segments than
    // one path spanning the whole gauge. Other browsers pay for the full filter region on every filtered element.
    const glowEachSolidSegment = IS_SAFARI && glowFilter !== undefined;

    // Masks and gradients are expensive to paint, so segments which are painted the same way share a single path
    // instead of each one getting its own set of effects.
    const solidPaths = new Map<string, { color: string; isTrack: boolean; arcs: string[] }>();
    const gradientArcs: string[] = [];

    for (let i = 0; i < segmentCountAdjusted; i++) {
      const value = min + ((max - min) / segmentCountAdjusted) * i;
      const segmentAngle = getValuePercentageForValue(fieldDisplay, value) * angleRange;
      const isTrack = segmentAngle < startValueAngle || segmentAngle >= startValueAngle + endValueAngle;
      const segmentStartAngle = startAngle + (angleRange / segmentCountAdjusted) * i + 0.01;
      const arc = drawRadialArcPath(segmentStartAngle, segmentArcLengthDeg, dimensions.radius);

      if (!isTrack && gradient) {
        gradientArcs.push(arc);
        continue;
      }

      const color = isTrack ? theme.colors.border.medium : (displayProcessor(value).color ?? FALLBACK_COLOR);
      const key = glowEachSolidSegment ? `${i}` : `${isTrack}-${color}`;
      const solidPath = solidPaths.get(key);
      if (solidPath) {
        solidPath.arcs.push(arc);
      } else {
        solidPaths.set(key, { color, isTrack, arcs: [arc] });
      }
    }

    const sharedProps = { arcLengthDeg: angleRange, dimensions, fieldDisplay, shape, startAngle };

    return (
      <g>
        <g filter={glowEachSolidSegment ? undefined : glowFilter}>
          {Array.from(solidPaths, ([key, { color, isTrack, arcs }]) => (
            <RadialArcPath
              key={key}
              {...sharedProps}
              pathData={arcs.join(' ')}
              color={color}
              glowFilter={glowEachSolidSegment ? glowFilter : undefined}
              data-testid={
                isTrack
                  ? selectors.components.Panels.Visualization.Gauge.Track
                  : selectors.components.Panels.Visualization.Gauge.Bar
              }
            />
          ))}
        </g>
        {gradient && gradientArcs.length > 0 && (
          <RadialArcPath
            {...sharedProps}
            pathData={gradientArcs.join(' ')}
            gradient={gradient}
            glowFilter={glowFilter}
            data-testid={selectors.components.Panels.Visualization.Gauge.Bar}
          />
        )}
      </g>
    );
  }
);

RadialBarSegmented.displayName = 'RadialBarSegmented';
