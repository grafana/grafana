import { css, cx } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { Icon, IconButton, Input, useStyles2 } from '@grafana/ui';

export type LogFieldsView = 'all' | 'displayed';

export interface LogFieldsHeaderProps {
  allCount: number;
  displayedCount: number;
  onCollapse(): void;
  onSearchChange(value: string): void;
  onViewChange(view: LogFieldsView): void;
  searchValue: string;
  view: LogFieldsView;
}

export const LogFieldsHeader = ({
  allCount,
  displayedCount,
  onCollapse,
  onSearchChange,
  onViewChange,
  searchValue,
  view,
}: LogFieldsHeaderProps) => {
  const styles = useStyles2(getStyles);

  return (
    <div className={styles.container}>
      <div className={styles.searchRow}>
        <Input
          data-testid={selectors.components.Logs.fieldsSidebar.searchInput}
          onChange={(e) => onSearchChange(e.currentTarget.value)}
          placeholder={t('logs.log-fields.search-placeholder', 'Search field names and values')}
          prefix={<Icon name="search" />}
          suffix={
            searchValue ? (
              <IconButton
                aria-label={t('logs.log-fields.clear-search', 'Clear')}
                name="times"
                onClick={() => onSearchChange('')}
              />
            ) : undefined
          }
          type="text"
          value={searchValue}
        />
        <IconButton
          className={styles.collapse}
          name="arrow-from-right"
          onClick={onCollapse}
          size="md"
          tooltip={t('logs.log-fields.collapse', 'Collapse sidebar')}
        />
      </div>
      <div className={styles.views}>
        <button
          aria-pressed={view === 'all'}
          className={cx(styles.pill, view === 'all' && styles.pillSelected)}
          onClick={() => onViewChange('all')}
          type="button"
        >
          {t('logs.log-fields.view-all', 'All')} <span className={styles.count}>{allCount}</span>
        </button>
        <button
          aria-pressed={view === 'displayed'}
          className={cx(styles.pill, view === 'displayed' && styles.pillSelected)}
          onClick={() => onViewChange('displayed')}
          type="button"
        >
          {t('logs.log-fields.view-displayed', 'Displayed')} <span className={styles.count}>{displayedCount}</span>
        </button>
      </div>
    </div>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(1),
      paddingBottom: theme.spacing(1),
    }),
    searchRow: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(1),
    }),
    collapse: css({
      margin: 0,
    }),
    views: css({
      display: 'flex',
      gap: theme.spacing(1),
    }),
    pill: css({
      background: 'transparent',
      border: `1px solid ${theme.colors.border.medium}`,
      borderRadius: theme.shape.radius.pill,
      color: theme.colors.text.secondary,
      cursor: 'pointer',
      fontSize: theme.typography.bodySmall.fontSize,
      fontWeight: theme.typography.fontWeightMedium,
      height: theme.spacing(theme.components.height.md),
      padding: theme.spacing(0, 1.5),
      whiteSpace: 'nowrap',
      '&:hover': {
        background: theme.colors.action.hover,
        color: theme.colors.text.primary,
      },
    }),
    pillSelected: css({
      background: theme.colors.action.selected,
      borderColor: theme.colors.border.strong,
      color: theme.colors.text.primary,
    }),
    count: css({
      color: theme.colors.text.primary,
      fontWeight: theme.typography.fontWeightBold,
    }),
  };
}
