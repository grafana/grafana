import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Alert, Stack, useStyles2 } from '@grafana/ui';

// How many failed folders the warning names before it sums up the rest.
const MAX_FOLDERS_SHOWN = 10;

interface FailedFolderLine {
  uid: string;
  /** The folder's name, as a path from the top folder so equal titles can be told apart. */
  label: string;
  /** Why checking the folder failed. */
  message: string;
}

interface Props {
  folders: FailedFolderLine[];
}

/**
 * Says which folders could not be checked for unsupported resources, and why. Their warnings are
 * unknown, so the folders carry none; they can still be selected, but resources that cannot be
 * migrated may be left behind without anyone knowing.
 */
export function FailedFoldersWarning({ folders }: Props) {
  const styles = useStyles2(getStyles);
  const shown = folders.slice(0, MAX_FOLDERS_SHOWN);

  return (
    <Alert
      severity="warning"
      title={t(
        'provisioning.migrate.counts-error-title',
        'Failed to retrieve whether the folders contain all supported resources'
      )}
    >
      <Stack direction="column" gap={1} alignItems="flex-start">
        <ul className={styles.list}>
          {shown.map(({ uid, label, message }) => (
            <li key={uid}>
              {label}: <code className={styles.error}>{message}</code>
            </li>
          ))}
          {folders.length > shown.length && (
            <li className={styles.more}>
              {t('provisioning.migrate.counts-error-more', '', {
                count: folders.length - shown.length,
                defaultValue_one: 'and {{count}} more folder',
                defaultValue_other: 'and {{count}} more folders',
              })}
            </li>
          )}
        </ul>
        <Trans i18nKey="provisioning.migrate.counts-error-body">
          You may still migrate these folders but they may contain resources that will be orphaned.
        </Trans>
      </Stack>
    </Alert>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  list: css({
    margin: 0,
    paddingLeft: theme.spacing(2.5),
    listStyle: 'disc',
  }),
  error: css({
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.bodySmall.fontSize,
    padding: theme.spacing(0, 0.5),
    background: theme.colors.background.secondary,
    borderRadius: theme.shape.radius.default,
  }),
  more: css({
    listStyle: 'none',
    color: theme.colors.text.secondary,
  }),
});
