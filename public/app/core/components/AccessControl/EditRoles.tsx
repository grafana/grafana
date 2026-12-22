import { skipToken } from '@reduxjs/toolkit/query';
import { type ReactNode, useState } from 'react';

import { Trans, t } from '@grafana/i18n';
import { Alert, Button, Stack } from '@grafana/ui';
import { useListRolesQuery } from 'app/api/clients/roles';
import { contextSrv } from 'app/core/services/context_srv';
import { type Role } from 'app/types/accessControl';

/** What a role picker needs to offer the roles that the viewer may assign. */
interface RoleOptions {
  roleOptions: Role[];
  isLoading: boolean;
  disabled: boolean;
}

interface Props {
  /** Pass false for a picker that assigns no custom roles, and so needs no options. */
  loadOptions?: boolean;
  /** Renders the role picker. */
  children: (options: RoleOptions) => ReactNode;
}

/** Keeps a role picker behind an "Edit roles" button, and loads the assignable roles once it opens. */
export function EditRoles({ loadOptions = true, children }: Props) {
  const [editing, setEditing] = useState(false);
  const options = useListRolesQuery(
    editing && loadOptions ? { delegatable: true, targetOrgId: contextSrv.user.orgId } : skipToken
  );

  return (
    <Stack direction="column" gap={2}>
      {editing ? (
        <Stack gap={2}>
          {children({ roleOptions: options.data ?? [], isLoading: options.isFetching, disabled: !!options.error })}
          <Button variant="secondary" onClick={() => setEditing(false)}>
            <Trans i18nKey="access-control.edit-roles.done">Done</Trans>
          </Button>
        </Stack>
      ) : (
        <div>
          <Button variant="secondary" icon="pen" onClick={() => setEditing(true)}>
            <Trans i18nKey="access-control.edit-roles.edit">Edit roles</Trans>
          </Button>
        </div>
      )}
      {Boolean(options.error) && (
        <Alert
          severity="warning"
          title={t('access-control.edit-roles.options-error', 'Unable to load available roles')}
        />
      )}
    </Stack>
  );
}
