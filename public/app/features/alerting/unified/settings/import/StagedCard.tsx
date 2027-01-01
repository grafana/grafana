import { css } from '@emotion/css';
import { type ReactNode } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, Stack, useStyles2 } from '@grafana/ui';

interface StagedCardProps {
  title: ReactNode;
  badge?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
}

/** The card a staged configuration is shown in: a header with title, badge and actions, then the content. */
export function StagedCard({ title, badge, actions, children }: StagedCardProps) {
  const styles = useStyles2(getStyles);
  return (
    <div className={styles.card}>
      <Stack direction="row" alignItems="center" justifyContent="space-between" gap={1} wrap="wrap">
        <Stack direction="row" alignItems="center" gap={1}>
          {title}
          {badge}
        </Stack>
        {actions && (
          <Stack direction="row" gap={1}>
            {actions}
          </Stack>
        )}
      </Stack>
      {children}
    </div>
  );
}

export function StagedConfigBadge({ isSyncManaged }: { isSyncManaged?: boolean }) {
  return isSyncManaged ? (
    <Badge color="green" icon="sync" text={t('alerting.settings.import.synced-badge', 'Synced · read-only')} />
  ) : (
    <Badge color="blue" icon="cloud-upload" text={t('alerting.settings.import.staged-badge', 'Staged · read-only')} />
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  card: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1),
    padding: theme.spacing(2),
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    background: theme.colors.background.primary,
  }),
});
