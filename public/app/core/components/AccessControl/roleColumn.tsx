import { t } from '@grafana/i18n';
import { type Column, Stack, Text } from '@grafana/ui';

/** The fields a row needs for the role column. Build `role` with `getRoleLabel`. */
export interface RoleColumnRow {
  role: string;
  description?: string;
}

/** A sortable column that shows a role's label with its description below. */
export function getRoleColumn<T extends RoleColumnRow>(): Column<T> {
  return {
    id: 'role',
    header: t('access-control.role-column.role', 'Role'),
    sortType: 'string',
    cell: ({ row: { original } }) => (
      <Stack direction="column" gap={0}>
        <Text>{original.role}</Text>
        {original.description && <Text color="secondary">{original.description}</Text>}
      </Stack>
    ),
  };
}
