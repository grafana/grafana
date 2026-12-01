import { css } from '@emotion/css';
import { useRef, useState } from 'react';
import Draggable, { type DraggableData } from 'react-draggable';

import type { GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Icon, Portal, useStyles2, useTheme2 } from '@grafana/ui';
import { useStoredBoolean } from 'app/core/hooks/useStored';

import { FEATURE_CONTROL_DRAG_HANDLE_CLASS, FeatureControlFlags } from './FeatureControlFlags';

const FEATURE_CONTROL_COLLAPSED_LOCAL_STORAGE_KEY = 'grafana.feature-control.collapsed';

// Rendered via LazyFeatureControlFloating, which owns the `isOpen` check.
export const FeatureControlFloating = () => {
  const theme = useTheme2();
  const styles = useStyles2(getStyles);
  const nodeRef = useRef<HTMLDivElement>(null);
  const [collapsed, setCollapsed] = useStoredBoolean(FEATURE_CONTROL_COLLAPSED_LOCAL_STORAGE_KEY, false);
  // Kept here (not inside Draggable) so the position survives collapsing and expanding.
  const [position, setPosition] = useState({ x: 0, y: 0 });

  const onDrag = (_: unknown, data: DraggableData) => setPosition({ x: data.x, y: data.y });

  if (collapsed) {
    return (
      <Portal zIndex={theme.zIndex.modal}>
        <button
          type="button"
          className={styles.pill}
          aria-label={t('feature-control.expand', 'Expand feature control')}
          onClick={() => setCollapsed(false)}
        >
          <Icon name="flask" />
          <Icon name="angle-left" />
        </button>
      </Portal>
    );
  }

  return (
    <Portal zIndex={theme.zIndex.modal}>
      <Draggable
        nodeRef={nodeRef}
        handle={`.${FEATURE_CONTROL_DRAG_HANDLE_CLASS}`}
        cancel="button, input, select, textarea, a"
        bounds="body"
        position={position}
        onDrag={onDrag}
        onStop={onDrag}
      >
        <div ref={nodeRef} className={styles.portal}>
          <FeatureControlFlags onCollapse={() => setCollapsed(true)} />
        </div>
      </Draggable>
    </Portal>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  portal: css({
    position: 'fixed',
    bottom: theme.spacing(3),
    right: theme.spacing(3),
    [`.${FEATURE_CONTROL_DRAG_HANDLE_CLASS}`]: {
      cursor: 'grab',
    },
  }),
  pill: css({
    position: 'fixed',
    top: '50%',
    right: 0,
    transform: 'translateY(-50%)',
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    padding: theme.spacing(1, 0.5, 1, 1),
    background: theme.colors.background.primary,
    color: theme.colors.text.primary,
    border: `1px solid ${theme.colors.border.medium}`,
    borderRight: 'none',
    borderRadius: theme.spacing(2, 0, 0, 2),
    boxShadow: theme.shadows.z2,
    cursor: 'pointer',
    '&:hover': {
      background: theme.colors.background.secondary,
    },
  }),
});
