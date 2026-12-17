import { css } from '@emotion/css';
import { useState } from 'react';

import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';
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
}

export const LogFieldGroups = ({
  activeFields,
  dataFrames,
  filters,
  groups,
  levelActive,
  onToggleField,
  onToggleLevel,
}: LogFieldGroupsProps) => {
  const styles = useStyles2(getStyles);
  const [expandedFields, setExpandedFields] = useState<string[]>([]);

  const toggleExpanded = (name: string) =>
    setExpandedFields((current) =>
      current.includes(name) ? current.filter((field) => field !== name) : [...current, name]
    );

  return (
    <Stack direction="column" gap={2}>
      {groups.map((group) => (
        <Stack direction="column" gap={0.5} key={group.id}>
          <Stack alignItems="center" gap={1}>
            <Text color="secondary">
              {group.icon === SERVICE_HEXAGON_CATEGORY_ICON ? <ServiceHexagonIcon /> : <Icon name={group.icon} />}
            </Text>
            <Text weight="medium">{group.label}</Text>
            <Text color="secondary">{group.fields.length}</Text>
          </Stack>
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
                              aria-expanded={expandedFields.includes(field.name)}
                              name={expandedFields.includes(field.name) ? 'angle-up' : 'angle-down'}
                              onClick={() => toggleExpanded(field.name)}
                              tooltip={
                                expandedFields.includes(field.name)
                                  ? t('logs.log-fields.hide-values', 'Hide values')
                                  : t('logs.log-fields.show-values', 'Show values')
                              }
                            />
                          )}
                        </div>
                      )}
                    </div>
                    {dataFrames && expandedFields.includes(field.name) && (
                      <Box paddingRight={1} paddingTop={1}>
                        <LogFieldValues dataFrames={dataFrames} filters={filters} name={field.name} />
                      </Box>
                    )}
                  </div>
                )
              )}
            </Stack>
          </Box>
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
