import { t } from '@grafana/i18n';
import { Tooltip, ToolbarButton } from '@grafana/ui';

interface TimeSyncButtonProps {
  isSynced: boolean;
  onClick: () => void;
}

export function TimeSyncButton(props: TimeSyncButtonProps) {
  const { onClick, isSynced } = props;

  const syncTimesTooltip = () => {
    const { isSynced } = props;
    const tooltip = isSynced
      ? t('explore.time-sync-button.tooltip-unsync-all-views', 'Unsync all views')
      : t('explore.time-sync-button.tooltip-sync-all-views', 'Sync all views to this time range');
    return <>{tooltip}</>;
  };

  return (
    <Tooltip content={syncTimesTooltip} placement="bottom">
      <ToolbarButton
        icon="link"
        variant={isSynced ? 'active' : 'canvas'}
        aria-label={
          isSynced
            ? t('explore.time-sync-button.aria-label-synced', 'Synced times')
            : t('explore.time-sync-button.aria-label-unsynced', 'Unsynced times')
        }
        onClick={onClick}
      />
    </Tooltip>
  );
}
