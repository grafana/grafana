import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { Box, Icon, IconButton, Input, RadioButtonGroup, Stack, useStyles2 } from '@grafana/ui';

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
      <Box direction="column" display="flex" gap={1} paddingBottom={2}>
        <Stack alignItems="center" gap={1}>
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
        </Stack>
        <RadioButtonGroup
          onChange={onViewChange}
          options={[
            { label: t('logs.log-fields.view-all', 'All {{total}}', { total: allCount }), value: 'all' },
            {
              label: t('logs.log-fields.view-displayed', 'Displayed {{total}}', { total: displayedCount }),
              value: 'displayed',
            },
          ]}
          size="sm"
          fullWidth
          disabledOptions={displayedCount === 0 ? ['displayed'] : undefined}
          value={view}
        />
      </Box>
    </div>
  );
};

function getStyles(theme: GrafanaTheme2) {
  return {
    container: css({
      borderBottom: `1px solid ${theme.colors.border.weak}`,
    }),
    collapse: css({
      margin: 0,
    }),
  };
}
