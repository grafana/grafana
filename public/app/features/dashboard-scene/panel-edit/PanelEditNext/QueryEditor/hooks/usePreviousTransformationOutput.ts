import { useMemo } from 'react';

import { type DataFrame } from '@grafana/data';
import { DataTopic } from '@grafana/schema';

import { type Transformation } from '../types';

import {
  NO_CONFIGS,
  precedingTransformations,
  type TransformationConfigs,
  transformationTopic,
  useFrameReplay,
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
 * Adds an empty frame for every query target that returned nothing, so it can still be picked.
 *
 * Judged by the query result `frames` was made from (`source`) as well as by `frames`: a target that did
 * return, but is missing from `frames`, was consumed by an earlier transformation and can no longer
 * match anything.
 */
function mergeWithEmptyFrames(
  frames: DataFrame[],
  source: DataFrame[],
  queryTargets: Array<{ refId: string }> = []
): DataFrame[] {
  const present = new Set([...frames, ...source].map(({ refId }) => refId));
  const missing = queryTargets.filter(({ refId }) => !present.has(refId));

  return [...frames, ...missing.map(({ refId }) => ({ refId, fields: [], length: 0 }))];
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

  const { frames: precedingOutput, source } = useFrameReplay(precedingConfigs, queryData);

  // Requested refIds are series queries; annotation frames do not come from them.
  const isAnnotationTopic =
    selectedTransformation !== null && transformationTopic(selectedTransformation) === DataTopic.Annotations;
  const requestedTargets = isAnnotationTopic ? undefined : queryTargets;

  return useMemo(
    () => (isInPipeline ? mergeWithEmptyFrames(precedingOutput, source, requestedTargets) : NO_FRAMES),
    [isInPipeline, precedingOutput, source, requestedTargets]
  );
}
