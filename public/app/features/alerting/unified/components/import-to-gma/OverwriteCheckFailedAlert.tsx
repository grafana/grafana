import { Trans, t } from '@grafana/i18n';
import { Alert, Button, Stack } from '@grafana/ui';

export function OverwriteCheckFailedAlert({ onRetry }: { onRetry: () => void }) {
  return (
    <Alert
      title={t('alerting.import-to-gma.overwrite-check-failed.title', 'Could not check the target folder')}
      severity="warning"
    >
      <Stack direction="column" gap={1} alignItems="flex-start">
        <Trans i18nKey="alerting.import-to-gma.overwrite-check-failed.body">
          Grafana could not check whether the target folder already contains rules in the namespaces being imported.
          Existing rules may be overwritten or removed during the import.
        </Trans>
        <Button variant="secondary" size="sm" onClick={onRetry}>
          <Trans i18nKey="alerting.import-to-gma.overwrite-check-failed.retry">Retry</Trans>
        </Button>
      </Stack>
    </Alert>
  );
}
