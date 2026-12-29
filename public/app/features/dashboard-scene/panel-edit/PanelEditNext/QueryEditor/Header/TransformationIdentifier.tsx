import { css } from '@emotion/css';
import { useMemo } from 'react';

import { type DataTransformerConfig, type PanelData, transformerUsesDynamicRefId } from '@grafana/data';
import { DataTopic } from '@grafana/schema';
import { useStyles2 } from '@grafana/ui';

import { usePreviousTransformationOutput } from '../hooks/usePreviousTransformationOutput';
import { useTransformationGeneratedRefId } from '../hooks/useTransformationGeneratedRefId';
import { framesForTopic, type TransformationConfigs, transformationTopic } from '../hooks/useTransformedFrames';
import { type Transformation } from '../types';
import { truncatedTextStyles } from '../utils';

import { EditableTransformationName } from './EditableTransformationName';

interface TransformationIdentifierProps {
  transformation: Transformation;
  transformations: Transformation[];
  systemTransformations: TransformationConfigs;
  data?: PanelData;
  /** Shown when this transformation produces no frame of its own to name. */
  fallbackName: string;
  onUpdate: (oldConfig: DataTransformerConfig, newConfig: DataTransformerConfig) => void;
}

/**
 * The transformation's name in a header: editable for the transformations that produce a frame of
 * their own, plain text for the rest.
 */
export function TransformationIdentifier({
  transformation,
  transformations,
  systemTransformations,
  data,
  fallbackName,
  onUpdate,
}: TransformationIdentifierProps) {
  const styles = useStyles2(getStyles);

  // Follows the configuration rather than the data, so the editor does not appear and disappear as
  // queries come and go.
  const canSetRefId = transformation.registryItem
    ? transformerUsesDynamicRefId(transformation.registryItem, transformation.transformConfig.options)
    : false;

  if (!canSetRefId) {
    return (
      <span className={styles.plainName} title={fallbackName}>
        {fallbackName}
      </span>
    );
  }

  return (
    <EditableIdentifier
      transformation={transformation}
      transformations={transformations}
      systemTransformations={systemTransformations}
      data={data}
      onUpdate={onUpdate}
    />
  );
}

/**
 * Split out so the replays below only run for the transformations that can use them. The stacked
 * editor mounts one identifier per transformation and hooks cannot sit behind a condition, so
 * inlining this would replay every preceding transformation for rows that render plain text.
 */
function EditableIdentifier({
  transformation,
  transformations,
  systemTransformations,
  data,
  onUpdate,
}: Omit<TransformationIdentifierProps, 'fallbackName'>) {
  const rawData = framesForTopic(data, transformation);

  const dynamicRefId = useTransformationGeneratedRefId({
    transformation,
    transformations,
    systemTransformations,
    rawData,
  });

  const queryTargets = data?.request?.targets;
  const previousOutput = usePreviousTransformationOutput({
    selectedTransformation: transformation,
    transformations,
    systemTransformations,
    queryData: rawData,
    queryTargets,
  });

  const isSeriesTopic = transformationTopic(transformation) === DataTopic.Series;
  const reservedRefIds = useMemo(() => {
    // Query names stay taken even once an earlier transformation has consumed their frames.
    const taken = isSeriesTopic && queryTargets ? [...previousOutput, ...queryTargets] : previousOutput;
    return taken.map(({ refId }) => refId).filter((refId): refId is string => !!refId);
  }, [isSeriesTopic, previousOutput, queryTargets]);

  return (
    <EditableTransformationName
      transformation={transformation}
      transformations={transformations}
      dynamicRefId={dynamicRefId}
      reservedRefIds={reservedRefIds}
      onUpdate={onUpdate}
    />
  );
}

const getStyles = () => ({
  plainName: css(truncatedTextStyles),
});
