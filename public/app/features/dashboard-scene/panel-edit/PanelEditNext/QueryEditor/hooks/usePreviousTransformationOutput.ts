import { useMemo } from 'react';

import { type DataFrame } from '@grafana/data';
import { DataTopic } from '@grafana/schema';

import { type Transformation } from '../types';

import {
  NO_CONFIGS,
  precedingTransformations,
  type TransformationConfigs,
  transformationTopic,
  useTransformedFrames,
} from './useTransformedFrames';

interface UsePreviousTransformationOutputOptions {
  selectedTransformation: Transformation | null;
  transformations: Transformation[];
  systemTransformations: TransformationConfigs;
  queryData: DataFrame[];
  queryTargets?: Array<{ refId: string }>;
}

/** Stable identity for "no frames to offer", so it does not re-run a consumer's effect. */
const NO_FRAMES: DataFrame[] = [];

/**
 * Merges data frames with empty frames for any requested refIds that didn't return results.
 * This ensures that all query targets are represented in the output, even if they returned no data.
 */
function mergeWithEmptyFrames(frames: DataFrame[], queryTargets?: Array<{ refId: string }>): DataFrame[] {
  const mergedResult = [...frames];
  queryTargets?.forEach((target) => {
    const refIdInResult = mergedResult.some((frame) => frame.refId === target.refId);
    if (!refIdInResult) {
      mergedResult.push({ refId: target.refId, fields: [], length: 0 });
    }
  });
  return mergedResult;
}

/**
 * Calculates the output of the previous transformation in the pipeline, for the filter display to
 * show which data frames are available for filtering.
 *
 * @param queryData - Query frames of the selected transformation's topic (see `framesForTopic`).
 * @returns Output of everything preceding the selected transformation, or the query result if
 * nothing does. Series-topic output includes empty frames for refIds that were requested but didn't
 * return results.
 */
export function usePreviousTransformationOutput({
  selectedTransformation,
  transformations,
  systemTransformations,
  queryData,
  queryTargets,
}: UsePreviousTransformationOutputOptions): DataFrame[] {
  // A transformation the pipeline does not contain has no preceding output to show, and neither does
  // a query that has not returned anything yet.
  const isInPipeline =
    selectedTransformation !== null &&
    queryData.length > 0 &&
    transformations.some(({ transformId }) => transformId === selectedTransformation.transformId);

  const precedingConfigs = useMemo(
    () =>
      selectedTransformation && isInPipeline
        ? precedingTransformations(selectedTransformation, transformations, systemTransformations)
        : NO_CONFIGS,
    [isInPipeline, selectedTransformation, transformations, systemTransformations]
  );

  const precedingOutput = useTransformedFrames(precedingConfigs, queryData);

  // Requested refIds are series queries; annotation frames do not come from them.
  const isAnnotationTopic =
    selectedTransformation !== null && transformationTopic(selectedTransformation) === DataTopic.Annotations;
  const requestedTargets = isAnnotationTopic ? undefined : queryTargets;

  return useMemo(
    () => (isInPipeline ? mergeWithEmptyFrames(precedingOutput, requestedTargets) : NO_FRAMES),
    [isInPipeline, precedingOutput, requestedTargets]
  );
}
