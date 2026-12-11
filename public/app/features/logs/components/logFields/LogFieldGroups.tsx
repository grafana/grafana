import { Box, Checkbox, Icon, Stack, Text } from '@grafana/ui';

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
}: LogFieldGroupsProps) => (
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
                <Checkbox key={field.type} label={field.label} onChange={onToggleLevel} value={levelActive} />
              ) : (
                <Checkbox
                  key={field.name}
                  label={field.label}
                  onChange={() => onToggleField(field.name)}
                  value={activeFields.includes(field.name)}
                />
              )
            )}
          </Stack>
        </Box>
      </Stack>
    ))}
  </Stack>
);
