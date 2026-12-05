import { css } from '@emotion/css';

import { AlertLabel } from '@grafana/alerting/unstable';
import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { Text, useStyles2 } from '@grafana/ui';

import { EmptyLabelValue, type GenericGroupedRow } from '../types';

import { GenericRow } from './GenericRow';
import { RowActions } from './InstanceCountBadges';
import { formatLabelValue } from './utils';

interface GroupRowProps {
  row: GenericGroupedRow;
  leftColumnWidth: number;
  depth?: number;
  isOpen: boolean;
  onToggle: () => void;
}

export const GroupRow = ({ row, leftColumnWidth, depth = 0, isOpen, onToggle }: GroupRowProps) => {
  const styles = useStyles2(getStyles);
  const isEmptyValue = row.metadata.value === EmptyLabelValue;

  return (
    <GenericRow
      data-testid={selectors.pages.Alerting.Triage.groupRow(formatLabelValue(row.metadata.value))}
      width={leftColumnWidth}
      title={
        isEmptyValue ? (
          <Text color="secondary" italic variant="bodySmall">
            {t('alerting.triage.group-row.no-label', 'No {{label}}', { label: row.metadata.label })}
          </Text>
        ) : (
          <AlertLabel
            size="sm"
            labelKey={row.metadata.label}
            value={formatLabelValue(row.metadata.value)}
            colorBy="key"
          />
        )
      }
      actions={<RowActions counts={row.instanceCounts} />}
      isOpen={isOpen}
      onToggle={onToggle}
      leftColumnClassName={styles.groupRow}
      rightColumnClassName={styles.empty}
      depth={depth}
    />
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  groupRow: css({
    backgroundColor: theme.colors.background.secondary,
    borderRadius: theme.shape.radius.default,
    border: `1px solid ${theme.colors.border.weak}`,
    marginTop: theme.spacing(0.5),
    marginBottom: theme.spacing(0.5),
  }),
  empty: css({}),
});
