import { css } from '@emotion/css';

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
            <Stack alignItems="flex-start" direction="column" gap={0.5}>
              {group.fields.map((field) =>
                field.type === 'level' ? (
                  <Checkbox
                    className={styles.checkbox}
                    key={field.type}
                    label={field.label}
                    onChange={onToggleLevel}
                    value={levelActive}
                  />
                ) : (
                  <Checkbox
                    className={styles.checkbox}
                    key={field.name}
                    label={field.label}
                    onChange={() => onToggleField(field.name)}
                    value={isFieldActive(field.name, activeFields)}
                  />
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

function getStyles() {
  return {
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
