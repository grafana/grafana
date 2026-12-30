import { t } from '@grafana/i18n';
import { Checkbox, Tooltip } from '@grafana/ui';

interface Props {
  /** Why the item can't be selected. */
  tooltip: string;
  value?: boolean;
  indeterminate?: boolean;
}

/** A selection checkbox the user can't change, with the reason in a tooltip. */
export function DisabledCheckbox({ tooltip, value = false, indeterminate }: Props) {
  return (
    <Tooltip content={tooltip}>
      <span>
        <Checkbox
          disabled
          value={value}
          indeterminate={indeterminate}
          aria-label={t('browse-dashboards.dashboards-tree.select-checkbox', 'Select')}
        />
      </span>
    </Tooltip>
  );
}
