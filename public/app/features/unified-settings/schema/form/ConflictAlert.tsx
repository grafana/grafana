import { t } from '@grafana/i18n';
import { Alert, Button, Stack } from '@grafana/ui';

interface Props {
  /** The editor focuses the alert by this id when it appears */
  id?: string;
  onReload: () => void;
  onRemove: () => void;
}

/** A save answered 409: someone changed the stored object after this form loaded it */
export function ConflictAlert({ id, onReload, onRemove }: Props) {
  return (
    <Alert
      id={id}
      tabIndex={-1}
      severity="warning"
      title={t('unified-settings.conflict.title', 'These settings were changed elsewhere')}
      onRemove={onRemove}
    >
      <Stack direction="column" alignItems="flex-start" gap={1}>
        <span>
          {t(
            'unified-settings.conflict.body',
            'Someone saved them after you opened this page, so your changes were not saved. Reload to see the current values, then make your changes again.'
          )}
        </span>
        <Button type="button" variant="secondary" size="sm" onClick={onReload}>
          {t('unified-settings.conflict.reload', 'Reload settings')}
        </Button>
      </Stack>
    </Alert>
  );
}
