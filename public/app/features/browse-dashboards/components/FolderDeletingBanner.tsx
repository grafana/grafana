import { dateTimeFormat } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, Stack, Text } from '@grafana/ui';
import { type FolderDTO } from 'app/types/folders';

interface Props {
  folder: Pick<FolderDTO, 'cascadeDelete'>;
}

/** Share of direct children already deleted; 0 when the total is unknown or zero. */
export function getCascadeDeletePercentage(total?: number, remaining?: number) {
  if (!total || total <= 0) {
    return 0;
  }
  const done = total - Math.min(Math.max(remaining ?? total, 0), total);
  return Math.round((done / total) * 100);
}

// A snapshot from when the page loaded: it is not refreshed until the page is reloaded
export function FolderDeletingBanner({ folder }: Props) {
  const { started, total, remaining, errors } = folder.cascadeDelete ?? {};

  return (
    <Alert
      severity="warning"
      title={t('browse-dashboards.folder-deleting-banner.title', 'This folder is being deleted')}
    >
      <Stack direction="column" gap={0.5}>
        {started !== undefined && (
          <Text>
            {t('browse-dashboards.folder-deleting-banner.started', 'Deletion started at {{time}}.', {
              time: dateTimeFormat(started),
            })}
          </Text>
        )}
        {Boolean(total) && remaining !== undefined && (
          <Text>
            {t(
              'browse-dashboards.folder-deleting-banner.progress',
              '{{percentage}}% done: {{remaining}} of {{total}} items directly inside this folder remain.',
              { percentage: getCascadeDeletePercentage(total, remaining), remaining, total }
            )}
          </Text>
        )}
        {errors && errors.length > 0 && (
          <>
            <Text weight="medium">{t('browse-dashboards.folder-deleting-banner.errors', 'Errors so far:')}</Text>
            <ul>
              {errors.map((error, i) => (
                <li key={i}>{error}</li>
              ))}
            </ul>
          </>
        )}
      </Stack>
    </Alert>
  );
}
