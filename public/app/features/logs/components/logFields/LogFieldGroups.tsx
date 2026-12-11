import { css } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { Box, Checkbox, Icon, Stack, Text, useStyles2 } from '@grafana/ui';

import { LOG_LINE_BODY_FIELD_NAME } from '../fieldSelector/logFields';
import { ServiceHexagonIcon } from '../otel/ServiceHexagonIcon';
import { SERVICE_HEXAGON_CATEGORY_ICON } from '../otel/details';

import { type LogFieldGroup } from './groupLogFields';

interface LogFieldGroupsProps {
  activeFields: string[];
  groups: LogFieldGroup[];
  levelActive: boolean;
  onToggleField(field: string): void;
  onToggleLevel?: () => void;
}

export const LogFieldGroups = ({
  activeFields,
  groups,
  levelActive,
  onToggleField,
  onToggleLevel,
}: LogFieldGroupsProps) => {
  const styles = useStyles2(getStyles);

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
          <Box paddingLeft={3}>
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
                  <div className={styles.row} key={field.name}>
                    <div className={styles.name}>
                      <Checkbox
                        className={styles.checkbox}
                        label={field.label}
                        onChange={() => onToggleField(field.name)}
                        value={isFieldActive(field.name, activeFields)}
                      />
                    </div>
                    {field.percentOfLines !== undefined && <FieldStats percent={field.percentOfLines} />}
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

const FieldStats = ({ percent }: { percent: number }) => {
  const styles = useStyles2(getStyles);

  return (
    <div className={styles.stats}>
      <div className={styles.bar}>
        <div className={styles.barFill} style={{ width: `${Math.min(100, Math.max(0, percent))}%` }} />
      </div>
      <Text color="secondary" tabular variant="bodySmall">
        {percent}%
      </Text>
      <Icon className={styles.expand} name="angle-down" />
    </div>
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
      flex: 1,
      minWidth: 0,
    }),
    stats: css({
      alignItems: 'center',
      display: 'flex',
      flexShrink: 0,
      gap: theme.spacing(0.5),
    }),
    bar: css({
      background: theme.colors.border.weak,
      borderRadius: theme.shape.radius.pill,
      height: theme.spacing(0.5),
      overflow: 'hidden',
      width: theme.spacing(3),
    }),
    barFill: css({
      background: theme.colors.text.secondary,
      height: '100%',
    }),
    expand: css({
      color: theme.colors.text.secondary,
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
