import { css } from '@emotion/css';
import { memo } from 'react';

import type { GrafanaTheme2 } from '@grafana/data';
import { ToolbarButton, useStyles2 } from '@grafana/ui';

import { useFeatureControlToggle } from './useFeatureControlToggle';

// Rendered via LazyFeatureControlButton, which owns the `isAccessible` check.
export const FeatureControlButton = memo(function FeatureControlButton() {
  const styles = useStyles2(getStyles);
  const { isOpen, isActive, label, tooltip, toggle } = useFeatureControlToggle();

  return (
    <ToolbarButton
      iconOnly
      icon={isActive ? 'flask-bubbling' : 'flask'}
      className={isActive ? styles.active : undefined}
      aria-label={label}
      aria-expanded={isOpen}
      variant={isOpen ? 'active' : 'default'}
      tooltip={tooltip}
      onClick={toggle}
    />
  );
});

const getStyles = (theme: GrafanaTheme2) => ({
  active: css({
    '&, &:focus': {
      color: theme.colors.warning.text,
    },
  }),
});
