import { css } from '@emotion/css';
import { useState } from 'react';

import { type DataFrame, type GrafanaTheme2, store } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Box, Checkbox, Icon, IconButton, Stack, Text, Tooltip, useStyles2 } from '@grafana/ui';

import { LOG_LINE_BODY_FIELD_NAME } from '../fieldSelector/logFields';
import { ServiceHexagonIcon } from '../otel/ServiceHexagonIcon';
import { SERVICE_HEXAGON_CATEGORY_ICON } from '../otel/details';

import { LogFieldValues, type LogFieldValueFilters } from './LogFieldValues';
import { PercentageBar } from './PercentageBar';
import { type LogFieldGroup } from './groupLogFields';

interface LogFieldGroupsProps {
  activeFields: string[];
  dataFrames?: DataFrame[];
  filters?: LogFieldValueFilters;
  groups: LogFieldGroup[];
  levelActive: boolean;
  onToggleField(field: string): void;
  onToggleLevel?: () => void;
  query?: string;
  storageKey?: string;
}

export const LogFieldGroups = ({
  activeFields,
  dataFrames,
  filters,
  groups,
  levelActive,
  onToggleField,
  onToggleLevel,
  query = '',
  storageKey,
}: LogFieldGroupsProps) => {
  const styles = useStyles2(getStyles);
  const [expandedFields, setExpandedFields] = useState<string[]>([]);
  const collapsedKey = storageKey ? `${storageKey}.fieldSelector.collapsedCategories` : undefined;
  const [collapsedGroups, setCollapsedGroups] = useState<string[]>(() =>
    collapsedKey ? store.getObject<string[]>(collapsedKey, []) : []
  );

  const toggleGroup = (id: string) => {
    const next = collapsedGroups.includes(id)
      ? collapsedGroups.filter((group) => group !== id)
      : [...collapsedGroups, id];
    setCollapsedGroups(next);
    if (collapsedKey) {
      store.setObject(collapsedKey, next);
    }
  };

  const toggleExpanded = (name: string) =>
    setExpandedFields((current) =>
      current.includes(name) ? current.filter((field) => field !== name) : [...current, name]
    );

  // A search has to show its matches, whatever the stored state is
  // A field listed only because of its values opens them, so the match is visible
  const isValueMatch = (label: string) => query !== '' && !label.toLowerCase().includes(query);
  const isValuesOpen = (name: string, label: string) => expandedFields.includes(name) || isValueMatch(label);
  const isCollapsed = (id: string) => !query && collapsedGroups.includes(id);

  return (
    <Stack direction="column" gap={2}>
      {groups.map((group) => (
        <Stack direction="column" gap={0.5} key={group.id}>
          <button
            aria-expanded={!isCollapsed(group.id)}
            className={styles.groupHeader}
            onClick={() => toggleGroup(group.id)}
            type="button"
          >
            <Icon name={isCollapsed(group.id) ? 'angle-right' : 'angle-down'} />
            <Text color="secondary">
              {group.icon === SERVICE_HEXAGON_CATEGORY_ICON ? <ServiceHexagonIcon /> : <Icon name={group.icon} />}
            </Text>
            <Text variant="bodySmall" weight="medium">
              {group.label}
            </Text>
            <Text color="secondary" variant="bodySmall">
              {group.fields.length}
            </Text>
          </button>
          {!isCollapsed(group.id) && (
            <Box paddingLeft={3} paddingRight={1}>
              <Stack direction="column" gap={0.5}>
                {group.fields.map((field) =>
                  field.type === 'level' ? (
                    <div className={styles.row} key={field.type}>
                      <div className={styles.name}>
                        <Checkbox
                          className={styles.checkbox}
                          label={field.label}
                          onChange={onToggleLevel}
                          value={levelActive}
                        />
                      </div>
                    </div>
                  ) : (
                    <div key={field.name}>
                      <div className={styles.row}>
                        <div className={styles.name}>
                          <Checkbox
                            className={styles.checkbox}
                            label={field.label}
                            onChange={() => onToggleField(field.name)}
                            value={isFieldActive(field.name, activeFields)}
                          />
                          {field.suggested && (
                            <Tooltip content={t('logs.log-fields.suggested-field', 'Suggested field')}>
                              <Icon className={styles.suggestedIcon} name="ai-sparkle" size="xs" />
                            </Tooltip>
                          )}
                        </div>
                        {field.percentOfLines !== undefined && (
                          <div className={styles.stats}>
                            <PercentageBar percent={field.percentOfLines} />
                            {dataFrames && (
                              <IconButton
                                aria-expanded={isValuesOpen(field.name, field.label)}
                                name={isValuesOpen(field.name, field.label) ? 'angle-up' : 'angle-down'}
                                onClick={() => toggleExpanded(field.name)}
                                tooltip={
                                  isValuesOpen(field.name, field.label)
                                    ? t('logs.log-fields.hide-values', 'Hide values')
                                    : t('logs.log-fields.show-values', 'Show values')
                                }
                              />
                            )}
                          </div>
                        )}
                      </div>
                      {dataFrames && isValuesOpen(field.name, field.label) && (
                        <Box paddingRight={1} paddingTop={1}>
                          <LogFieldValues
                            dataFrames={dataFrames}
                            filterQuery={isValueMatch(field.label) ? query : undefined}
                            filters={filters}
                            name={field.name}
                          />
                        </Box>
                      )}
                    </div>
                  )
                )}
              </Stack>
            </Box>
          )}
        </Stack>
      ))}
    </Stack>
  );
};

// The log line body is what the logs panel shows when no fields are displayed
function isFieldActive(name: string, activeFields: string[]) {
  return activeFields.includes(name) || (name === LOG_LINE_BODY_FIELD_NAME && activeFields.length === 0);
}

function getStyles(theme: GrafanaTheme2) {
  return {
    groupHeader: css({
      alignItems: 'center',
      background: 'none',
      border: 'none',
      color: theme.colors.text.primary,
      cursor: 'pointer',
      display: 'flex',
      gap: theme.spacing(1),
      padding: 0,
    }),
    row: css({
      alignItems: 'center',
      display: 'flex',
      gap: theme.spacing(1),
      justifyContent: 'space-between',
    }),
    // Lets the name shrink so a long one gets an ellipsis instead of pushing the stats out
    name: css({
      alignItems: 'center',
      display: 'flex',
      flex: 1,
      gap: theme.spacing(0.5),
      minWidth: 0,
    }),
    suggestedIcon: css({
      color: theme.colors.text.secondary,
      flexShrink: 0,
    }),
    stats: css({
      alignItems: 'center',
      display: 'flex',
      flexShrink: 0,
      gap: theme.spacing(0.5),
    }),
    // Selects the label text inside the Checkbox, so this is a bit fragile
    checkbox: css({
      maxWidth: '100%',
      '> span': {
        display: 'block',
        maxWidth: '100%',
        overflow: 'hidden',
        textOverflow: 'ellipsis',
        whiteSpace: 'nowrap',
      },
    }),
  };
}
