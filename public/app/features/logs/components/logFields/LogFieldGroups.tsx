import { Box, Icon, Stack, Text } from '@grafana/ui';

import { ServiceHexagonIcon } from '../otel/ServiceHexagonIcon';
import { SERVICE_HEXAGON_CATEGORY_ICON } from '../otel/details';

import { type LogFieldGroup } from './groupLogFields';

interface LogFieldGroupsProps {
  groups: Array<LogFieldGroup<{ name: string }>>;
}

export const LogFieldGroups = ({ groups }: LogFieldGroupsProps) => (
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
            {group.fields.map((field) => (
              <Text key={field.name} variant="bodySmall">
                {field.name}
              </Text>
            ))}
          </Stack>
        </Box>
      </Stack>
    ))}
  </Stack>
);
