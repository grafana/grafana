import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { Text, useStyles2 } from '@grafana/ui';

interface PercentageBarProps {
  percent: number;
}

export const PercentageBar = ({ percent }: PercentageBarProps) => {
  const styles = useStyles2(getStyles);

  return (
    <div className={styles.container}>
      <div className={styles.bar}>
        <div className={styles.fill} style={{ width: `${Math.min(100, Math.max(0, percent))}%` }} />
      </div>
      <Text color="secondary" tabular variant="bodySmall">
        {percent}%
      </Text>
    </div>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      alignItems: 'center',
      display: 'flex',
      flexShrink: 0,
      gap: theme.spacing(0.5),
    }),
    bar: css({
      background: theme.colors.border.weak,
      borderRadius: theme.shape.radius.pill,
      height: theme.spacing(0.5),
      overflow: 'hidden',
      width: theme.spacing(3),
    }),
    fill: css({
      background: theme.colors.text.secondary,
      height: '100%',
    }),
  };
}
