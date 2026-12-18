import { css, cx } from '@emotion/css';
import { memoize } from 'micro-memoize';
import { useEffect, useRef } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { CloseButton, IconButton, useStyles2, VizTooltipHeader } from '@grafana/ui';

import { AnnotationAlertState } from './AnnotationAlertState';
import { AnnotationAvatar } from './AnnotationAvatar';

export function AnnotationTooltipHeader({
  clusterLength,
  clusterIndex,
  avatarImg,
  alertState,
  timeRange,
  canEdit,
  canDelete,
  isPinned,
  onEdit,
  onDelete,
  onRemove,
  isCluster = false,
}: {
  clusterLength?: string;
  clusterIndex?: number;
  avatarImg?: string | undefined;
  alertState?: string | undefined;
  timeRange: string;
  canEdit: false | boolean;
  canDelete: boolean;
  isPinned: boolean;
  onEdit?: () => void;
  onDelete?: () => void;
  onRemove?: (e: React.MouseEvent<HTMLButtonElement>) => void;
  isCluster?: boolean;
}) {
  const styles = useStyles2(memoize(getStyles));
  const headerRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (isPinned) {
      headerRef.current?.querySelector('button')?.focus();
    }
  }, [isPinned]);

  return (
    <div ref={headerRef} className={cx(styles.header, isCluster && styles.cluster)}>
      {Boolean(clusterIndex || avatarImg || alertState) && (
        <span className={styles.meta}>
          {clusterIndex && <span className={styles.clusterIndex}>{clusterIndex}</span>}
          <AnnotationAvatar src={avatarImg} />
          <AnnotationAlertState alertState={alertState} />
        </span>
      )}
      <VizTooltipHeader item={{ label: clusterLength ?? '', value: timeRange }} isPinned={isPinned} />
      {(canEdit || canDelete) && (
        <span className={styles.controls}>
          {canEdit && (
            <IconButton
              name={'pen'}
              className={styles.actionButton}
              onClick={onEdit}
              tooltip={t('timeseries.annotation-tooltip2.tooltip-edit', 'Edit')}
            />
          )}
          {canDelete && (
            <IconButton
              name={'trash-alt'}
              className={styles.actionButton}
              onClick={onDelete}
              tooltip={t('timeseries.annotation-tooltip2.tooltip-delete', 'Delete')}
            />
          )}
        </span>
      )}
      {onRemove && isPinned && (
        <CloseButton onClick={onRemove} aria-label={t('timeseries.annotation-editor2.tooltip-close', 'Close')} />
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  header: css({
    display: 'flex',
    alignItems: 'center',
  }),
  cluster: css({
    background: theme.colors.background.elevated,
    position: 'sticky',
    top: 0,
    left: 0,
    zIndex: 1,
    boxShadow: theme.shadows.z1,
    borderBottom: `1px solid ${theme.colors.border.weak}`,
  }),
  meta: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    paddingLeft: theme.spacing(1),
    whiteSpace: 'nowrap',
  }),
  clusterIndex: css({
    fontWeight: theme.typography.fontWeightBold,
  }),
  controls: css({
    display: 'flex',
    alignSelf: 'flex-start',
    marginTop: 5,
    marginRight: theme.spacing(2.5),
  }),
  actionButton: css({
    // Scale the artwork without changing the button's layout or hover target.
    // The close button appears smaller than other icons so this keeps things looking consistent.
    svg: {
      transform: 'scale(0.75)',
    },
  }),
});
