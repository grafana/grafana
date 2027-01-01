import { css } from '@emotion/css';
import { useCallback } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { ClipboardButton, Drawer, Icon, JSONFormatter, Stack, useStyles2 } from '@grafana/ui';
import { getPrettyJSON } from 'app/features/inspector/utils/utils';

import { usePanelContext, useQueryEditorUIContext, useQueryRunnerContext } from './QueryEditorContext';
import { useTransformationDebugData } from './hooks/useTransformationDebugData';
import { framesForTopic } from './hooks/useTransformedFrames';

export function TransformationDebugDisplay() {
  const { selectedTransformation, transformToggles } = useQueryEditorUIContext();
  const { data } = useQueryRunnerContext();
  const { transformations, systemTransformations } = usePanelContext();

  const styles = useStyles2(getStyles);

  const { input, output } = useTransformationDebugData({
    selectedTransformation,
    transformations,
    systemTransformations: systemTransformations.prepend,
    data: framesForTopic(data, selectedTransformation),
    isActive: transformToggles.showDebug,
  });
  const getInputJson = useCallback(() => getPrettyJSON(input), [input]);
  const getOutputJson = useCallback(() => getPrettyJSON(output), [output]);
  const copyInputDataLabel = t(
    'query-editor-next.transformation-debug.copy-input-data',
    'Copy input data to clipboard'
  );
  const copyOutputDataLabel = t(
    'query-editor-next.transformation-debug.copy-output-data',
    'Copy output data to clipboard'
  );

  if (!transformToggles.showDebug || !selectedTransformation) {
    return null;
  }

  return (
    <Drawer
      title={t('query-editor-next.transformation-debug.title', 'Debug transformation')}
      subtitle={selectedTransformation.registryItem?.name}
      onClose={transformToggles.toggleDebug}
    >
      <Stack direction="row" gap={1}>
        <div className={styles.debug}>
          <div className={styles.debugTitle}>
            <Trans i18nKey="query-editor-next.transformation-debug.input-data">Input data</Trans>
            <ClipboardButton
              aria-label={copyInputDataLabel}
              icon="copy"
              size="sm"
              fill="text"
              getText={getInputJson}
              tooltip={copyInputDataLabel}
            />
          </div>
          <div className={styles.debugJson}>
            <JSONFormatter json={input} />
          </div>
        </div>
        <div className={styles.debugSeparator}>
          <Icon name="arrow-right" />
        </div>
        <div className={styles.debug}>
          <div className={styles.debugTitle}>
            <Trans i18nKey="query-editor-next.transformation-debug.output-data">Output data</Trans>
            <ClipboardButton
              aria-label={copyOutputDataLabel}
              icon="copy"
              size="sm"
              fill="text"
              getText={getOutputJson}
              tooltip={copyOutputDataLabel}
            />
          </div>
          <div className={styles.debugJson}>
            <JSONFormatter json={output} />
          </div>
        </div>
      </Stack>
    </Drawer>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  return {
    debugSeparator: css({
      width: '48px',
      minHeight: '300px',
      display: 'flex',
      alignItems: 'center',
      alignSelf: 'stretch',
      justifyContent: 'center',
      margin: `0 ${theme.spacing(0.5)}`,
      color: theme.colors.primary.text,
    }),
    debugTitle: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      padding: `${theme.spacing(1)} ${theme.spacing(0.25)}`,
      ...theme.typography.bodySmall,
      color: theme.colors.text.primary,
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      flexGrow: 0,
      flexShrink: 1,
    }),
    debug: css({
      marginTop: theme.spacing(1),
      padding: `0 ${theme.spacing(1, 1, 1)}`,
      border: `1px solid ${theme.colors.border.weak}`,
      background: `${theme.isLight ? theme.v1.palette.white : theme.v1.palette.gray05}`,
      borderRadius: theme.shape.radius.default,
      width: '100%',
      minHeight: '300px',
      display: 'flex',
      flexDirection: 'column',
      alignSelf: 'stretch',
    }),
    debugJson: css({
      flexGrow: 1,
      height: '100%',
      overflow: 'hidden',
      padding: theme.spacing(0.5),
    }),
  };
};
