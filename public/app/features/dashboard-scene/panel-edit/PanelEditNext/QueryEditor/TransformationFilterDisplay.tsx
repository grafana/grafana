import { css } from '@emotion/css';
import { useCallback, useMemo } from 'react';

import { type DataTransformerConfig, type GrafanaTheme2, type MatcherConfig, type PanelData } from '@grafana/data';
import { t } from '@grafana/i18n';
import { DataTopic } from '@grafana/schema';
import { Combobox, Field, Stack, useStyles2 } from '@grafana/ui';
import { FrameMultiSelectionEditor } from 'app/features/dashboard/components/TransformationsEditor/FrameSelectionEditor';

import { usePreviousTransformationOutput } from './hooks/usePreviousTransformationOutput';
import { framesForTopic, type TransformationConfigs } from './hooks/useTransformedFrames';
import { type Transformation } from './types';

interface TransformationFilterEditorProps {
  transformation: Transformation | null;
  transformations: Transformation[];
  systemTransformations: TransformationConfigs;
  queryData?: PanelData;
  onUpdate: (oldConfig: DataTransformerConfig, newConfig: DataTransformerConfig) => void;
}

/**
 * Displays transformation filter options to control which data frames
 * the transformation applies to. This is shown inline in the editor
 * when a filter property exists on the transformation config.
 *
 * Shows the output of the previous transformation (or raw query data if this is the first transformation).
 */
export function TransformationFilterEditor({
  transformation,
  transformations,
  systemTransformations,
  queryData,
  onUpdate,
}: TransformationFilterEditorProps) {
  const styles = useStyles2(getStyles);

  const onChange = useCallback(
    (newConfig: DataTransformerConfig) => {
      if (transformation) {
        onUpdate(transformation.transformConfig, newConfig);
      }
    },
    [transformation, onUpdate]
  );

  const filterOptions = useMemo(() => {
    const config = transformation?.transformConfig;

    return {
      showTopic: true,
      showFilter: config?.topic !== DataTopic.Annotations,
      source: [
        {
          value: DataTopic.Series,
          label: t('query-editor-next.transformation-filter.series', 'Query and Transformation results'),
        },
        {
          value: DataTopic.Annotations,
          label: t('query-editor-next.transformation-filter.annotations', 'Annotation data'),
        },
      ],
    };
  }, [transformation]);

  if (!transformation) {
    return null;
  }

  const config = transformation.transformConfig;

  // Only show filter if it's configured on the transformation
  // Note: `topic` is a related filter property for annotation filtering
  const shouldShowFilter = config.filter != null || config.topic != null;

  if (!shouldShowFilter) {
    return null;
  }

  return (
    <div className={styles.wrapper}>
      <Field
        className={styles.field}
        noMargin
        label={t('query-editor-next.transformation-filter.label', 'Apply transformation to')}
      >
        <Stack direction="column" gap={1}>
          {filterOptions.showTopic && (
            <Combobox
              isClearable={true}
              options={filterOptions.source}
              value={config.topic}
              placeholder={filterOptions.source[0].label}
              onChange={(option) => {
                onChange({
                  ...config,
                  topic: option?.value,
                });
              }}
            />
          )}
          {filterOptions.showFilter && config.filter && (
            <FramePicker
              filter={config.filter}
              transformation={transformation}
              transformations={transformations}
              systemTransformations={systemTransformations}
              queryData={queryData}
              onChange={(filter) => onChange({ ...config, filter })}
            />
          )}
        </Stack>
      </Field>
    </div>
  );
}

interface FramePickerProps extends Omit<TransformationFilterEditorProps, 'onUpdate'> {
  filter: MatcherConfig;
  onChange: (filter?: MatcherConfig) => void;
}

/**
 * Split out so the replay below only runs while the picker is shown. The editor already replays the
 * same transformations for its input, so inlining this would run them twice for every transformation.
 */
function FramePicker({
  filter,
  transformation,
  transformations,
  systemTransformations,
  queryData,
  onChange,
}: FramePickerProps) {
  const data = usePreviousTransformationOutput({
    selectedTransformation: transformation,
    transformations,
    systemTransformations,
    queryData: framesForTopic(queryData, transformation),
    queryTargets: queryData?.request?.targets,
  });
  const context = useMemo(() => ({ data }), [data]);

  return <FrameMultiSelectionEditor value={filter} context={context} onChange={onChange} />;
}

const getStyles = (theme: GrafanaTheme2) => ({
  wrapper: css({
    padding: theme.spacing(2),
    border: `2px solid ${theme.colors.background.secondary}`,
    borderRadius: theme.shape.radius.default,
    marginBottom: theme.spacing(2),
  }),
  field: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1),
  }),
});
