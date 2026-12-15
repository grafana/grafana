import { css, cx } from '@emotion/css';
import { memo, type ReactElement, useEffect, useRef, useState } from 'react';

import { type GrafanaTheme2, OrgRole } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { Button, ConfirmButton, Field, Icon, Modal, Tooltip, useStyles2, Stack, TextLink } from '@grafana/ui';
import { UserRolePicker } from 'app/core/components/RolePicker/UserRolePicker';
import { fetchRoleOptions, updateUserRoles } from 'app/core/components/RolePicker/api';
import { OrgPicker, type OrgSelectItem } from 'app/core/components/Select/OrgPicker';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction, type Role } from 'app/types/accessControl';
import { type Organization } from 'app/types/organization';
import { type UserOrg, type UserDTO } from 'app/types/user';

import { OrgRolePicker } from './OrgRolePicker';

interface Props {
  orgs: UserOrg[];
  user?: UserDTO;
  isExternalUser?: boolean;

  onOrgRemove: (orgId: number) => void;
  onOrgRoleChange: (orgId: number, newRole: OrgRole) => void | Promise<unknown>;
  onOrgAdd: (orgId: number, role: OrgRole) => void | Promise<unknown>;
}

export const UserOrgs = memo(({ user, orgs, isExternalUser, onOrgRoleChange, onOrgRemove, onOrgAdd }: Props) => {
  const [showAddOrgModal, setShowAddOrgModal] = useState(false);
  const addToOrgButtonRef = useRef<HTMLButtonElement>(null);

  const showOrgAddModal = () => {
    setShowAddOrgModal(true);
  };

  const dismissOrgAddModal = () => {
    setShowAddOrgModal(false);
    addToOrgButtonRef.current?.focus();
  };

  const canAddToOrg = contextSrv.hasPermission(AccessControlAction.OrgUsersAdd) && !isExternalUser;

  return (
    <div>
      <Stack gap={1.5} direction="column">
        <table className="filter-table form-inline">
          <tbody>
            {orgs.map((org, index) => (
              <OrgRow
                key={`${org.orgId}-${index}`}
                isExternalUser={isExternalUser}
                user={user}
                org={org}
                onOrgRoleChange={onOrgRoleChange}
                onOrgRemove={onOrgRemove}
              />
            ))}
          </tbody>
        </table>

        <div>
          {canAddToOrg && (
            <Button variant="secondary" onClick={showOrgAddModal} ref={addToOrgButtonRef}>
              <Trans i18nKey="admin.user-orgs.add-button">Add user to organization</Trans>
            </Button>
          )}
        </div>
        <AddToOrgModal
          user={user}
          userOrgs={orgs}
          isOpen={showAddOrgModal}
          onOrgAdd={onOrgAdd}
          onOrgRoleChange={onOrgRoleChange}
          onDismiss={dismissOrgAddModal}
        />
      </Stack>
    </div>
  );
});
UserOrgs.displayName = 'UserOrgs';

const getOrgRowStyles = (theme: GrafanaTheme2) => {
  return {
    removeButton: css({
      marginRight: '0.6rem',
      textDecoration: 'underline',
      color: theme.v1.palette.blue95,
    }),
    label: css({
      fontWeight: 500,
    }),
    disabledTooltip: css({
      display: 'flex',
    }),
    tooltipItem: css({
      marginLeft: '5px',
    }),
    tooltipItemLink: css({
      color: theme.v1.palette.blue95,
    }),
    rolePickerWrapper: css({
      display: 'flex',
    }),
    rolePicker: css({
      flex: 'auto',
      marginRight: theme.spacing(1),
    }),
  };
};

interface OrgRowProps {
  user?: UserDTO;
  org: UserOrg;
  isExternalUser?: boolean;
  onOrgRemove: (orgId: number) => void;
  onOrgRoleChange: (orgId: number, newRole: OrgRole) => void | Promise<unknown>;
}

const OrgRow = memo(({ user, org, isExternalUser, onOrgRemove, onOrgRoleChange }: OrgRowProps) => {
  const [currentRole, setCurrentRole] = useState(org.role);
  const [isChangingRole, setIsChangingRole] = useState(false);
  const [roleOptions, setRoleOptions] = useState<Role[]>([]);
  const styles = useStyles2(getOrgRowStyles);

  useEffect(() => {
    if (contextSrv.licensedAccessControlEnabled()) {
      if (contextSrv.hasPermission(AccessControlAction.ActionRolesList)) {
        fetchRoleOptions(org.orgId)
          .then((roles) => setRoleOptions(roles))
          .catch((e) => console.error(e));
      }
    }
  }, [org.orgId]);

  const handleOrgRemove = async () => {
    onOrgRemove(org.orgId);
  };

  const handleChangeRoleClick = () => {
    setIsChangingRole(true);
    setCurrentRole(org.role);
  };

  const handleOrgRoleChange = (newRole: OrgRole) => {
    setCurrentRole(newRole);
  };

  const handleOrgRoleSave = async () => {
    try {
      await onOrgRoleChange(org.orgId, currentRole);
      setIsChangingRole(false);
    } catch {
      setCurrentRole(org.role);
    }
  };

  const handleCancelClick = () => {
    setIsChangingRole(false);
  };

  const handleBasicRoleChange = (newRole: OrgRole) => {
    return onOrgRoleChange(org.orgId, newRole);
  };

  const authSource = user?.authLabels?.length && user?.authLabels[0];
  const lockMessage = authSource ? `Synced via ${authSource}` : '';
  const labelClass = cx('width-16', styles.label);
  const canChangeRole = contextSrv.hasPermission(AccessControlAction.OrgUsersWrite);
  const canRemoveFromOrg = contextSrv.hasPermission(AccessControlAction.OrgUsersRemove) && !isExternalUser;
  const rolePickerDisabled = isExternalUser || !canChangeRole;

  const inputId = `${org.name}-input`;
  return (
    <tr>
      <td className={labelClass}>
        <label htmlFor={inputId}>{org.name}</label>
      </td>
      {contextSrv.licensedAccessControlEnabled() ? (
        <td>
          <div className={styles.rolePickerWrapper}>
            <div className={styles.rolePicker}>
              <UserRolePicker
                userId={user?.id || 0}
                orgId={org.orgId}
                basicRole={org.role}
                roleOptions={roleOptions}
                onBasicRoleChange={handleBasicRoleChange}
                basicRoleDisabled={rolePickerDisabled}
                basicRoleDisabledMessage="This user's role is not editable because it is synchronized from your auth provider.
                  Refer to the Grafana authentication docs for details."
              />
            </div>
            {isExternalUser && <ExternalUserTooltip lockMessage={lockMessage} />}
          </div>
        </td>
      ) : (
        <>
          {isChangingRole ? (
            <td>
              <OrgRolePicker inputId={inputId} value={currentRole} onChange={handleOrgRoleChange} autoFocus />
            </td>
          ) : (
            <td className="width-25">{org.role}</td>
          )}
          <td colSpan={1}>
            {canChangeRole && (
              <ChangeOrgButton
                lockMessage={lockMessage}
                isExternalUser={isExternalUser}
                onChangeRoleClick={handleChangeRoleClick}
                onCancelClick={handleCancelClick}
                onOrgRoleSave={handleOrgRoleSave}
              />
            )}
          </td>
        </>
      )}
      <td colSpan={1}>
        {canRemoveFromOrg && (
          <ConfirmButton
            confirmText={t('admin.un-themed-org-row.confirmText-confirm-removal', 'Confirm removal')}
            confirmVariant="destructive"
            onCancel={handleCancelClick}
            onConfirm={handleOrgRemove}
          >
            {t('admin.user-orgs.remove-button', 'Remove from organization')}
          </ConfirmButton>
        )}
      </td>
    </tr>
  );
});
OrgRow.displayName = 'OrgRow';

const getAddToOrgModalStyles = () => ({
  modal: css({
    width: '500px',
  }),
  buttonRow: css({
    textAlign: 'center',
  }),
  modalContent: css({
    overflow: 'visible',
  }),
});

interface AddToOrgModalProps {
  isOpen: boolean;
  user?: UserDTO;
  userOrgs: UserOrg[];
  onOrgAdd(orgId: number, role: string): void | Promise<unknown>;
  onOrgRoleChange(orgId: number, role: OrgRole): void | Promise<unknown>;

  onDismiss?(): void;
}

const AddToOrgModal = memo(({ isOpen, user, userOrgs, onOrgAdd, onOrgRoleChange, onDismiss }: AddToOrgModalProps) => {
  const [selectedOrg, setSelectedOrg] = useState<Organization | null>(null);
  const [role, setRole] = useState<OrgRole>(OrgRole.Viewer);
  const [roleOptions, setRoleOptions] = useState<Role[]>([]);
  const [pendingRoles, setPendingRoles] = useState<Role[]>([]);
  const [isAdding, setIsAdding] = useState(false);
  const addedOrgRoles = useRef(new Map<number, OrgRole>());
  const selectedOrgId = useRef<number | undefined>(undefined);
  const styles = useStyles2(getAddToOrgModalStyles);

  const onOrgSelect = (org: OrgSelectItem) => {
    selectedOrgId.current = org.value?.id;
    setPendingRoles([]);
    setRoleOptions([]);
    const userOrg = userOrgs.find((userOrg) => userOrg.orgId === org.value?.id);
    setSelectedOrg(org.value!);
    setRole(userOrg?.role || OrgRole.Viewer);
    if (contextSrv.licensedAccessControlEnabled()) {
      if (contextSrv.hasPermission(AccessControlAction.ActionRolesList)) {
        fetchRoleOptions(org.value?.id)
          .then((roles) => {
            if (selectedOrgId.current === org.value?.id) {
              setRoleOptions(roles);
            }
          })
          .catch((e) => console.error(e));
      }
    }
  };

  const onAddUserToOrg = async () => {
    const orgId = selectedOrg!.id;
    setIsAdding(true);
    try {
      if (!addedOrgRoles.current.has(orgId)) {
        await onOrgAdd(orgId, role);
        addedOrgRoles.current.set(orgId, role);
      } else if (addedOrgRoles.current.get(orgId) !== role) {
        await onOrgRoleChange(orgId, role);
        addedOrgRoles.current.set(orgId, role);
      }
      if (contextSrv.licensedAccessControlEnabled()) {
        if (contextSrv.hasPermission(AccessControlAction.ActionUserRolesAdd)) {
          if (user && pendingRoles.length) {
            await updateUserRoles(pendingRoles, user.id, orgId);
          }
        }
      }
      onCancel();
    } catch {
      // The mutation handler reports the error; keep the dialog open for correction.
    } finally {
      setIsAdding(false);
    }
  };

  const onCancel = () => {
    // clear selectedOrg when modal is canceled
    setSelectedOrg(null);
    selectedOrgId.current = undefined;
    addedOrgRoles.current.clear();
    setPendingRoles([]);
    setRoleOptions([]);
    setRole(OrgRole.Viewer);
    if (onDismiss) {
      onDismiss();
    }
  };

  return (
    <Modal
      className={styles.modal}
      contentClassName={styles.modalContent}
      title={t('admin.add-to-org-modal.title-add-to-an-organization', 'Add to an organization')}
      isOpen={isOpen}
      onDismiss={onCancel}
    >
      <Stack direction="column" gap={2}>
        <Field noMargin label={t('admin.add-to-org-modal.label-organization', 'Organization')}>
          <OrgPicker inputId="new-org-input" onSelected={onOrgSelect} excludeOrgs={userOrgs} autoFocus />
        </Field>
        <Field noMargin label={t('admin.add-to-org-modal.label-role', 'Role')} disabled={selectedOrg === null}>
          <UserRolePicker
            userId={user?.id || 0}
            orgId={selectedOrg?.id}
            basicRole={role}
            onBasicRoleChange={setRole}
            basicRoleDisabled={false}
            roleOptions={roleOptions}
            apply={true}
            onApplyRoles={setPendingRoles}
            pendingRoles={pendingRoles}
          />
        </Field>
        <Modal.ButtonRow>
          <Stack gap={2} justifyContent="center">
            <Button variant="secondary" fill="outline" onClick={onCancel}>
              <Trans i18nKey="admin.user-orgs-modal.cancel-button">Cancel</Trans>
            </Button>
            <Button variant="primary" disabled={selectedOrg === null || isAdding} onClick={onAddUserToOrg}>
              <Trans i18nKey="admin.user-orgs-modal.add-button">Add to organization</Trans>
            </Button>
          </Stack>
        </Modal.ButtonRow>
      </Stack>
    </Modal>
  );
});
AddToOrgModal.displayName = 'AddToOrgModal';

interface ChangeOrgButtonProps {
  lockMessage?: string;
  isExternalUser?: boolean;
  onChangeRoleClick: () => void;
  onCancelClick: () => void;
  onOrgRoleSave: () => void;
}

const getChangeOrgButtonTheme = (theme: GrafanaTheme2) => ({
  disabledTooltip: css({
    display: 'flex',
  }),
  tooltipItemLink: css({
    color: theme.v1.palette.blue95,
  }),
  lockMessageClass: css({
    fontStyle: 'italic',
    marginLeft: '1.8rem',
    marginRight: '0.6rem',
  }),
  icon: css({
    lineHeight: 2,
  }),
});

function ChangeOrgButton({
  lockMessage,
  onChangeRoleClick,
  isExternalUser,
  onOrgRoleSave,
  onCancelClick,
}: ChangeOrgButtonProps): ReactElement {
  const styles = useStyles2(getChangeOrgButtonTheme);
  return (
    <div className={styles.disabledTooltip}>
      {isExternalUser ? (
        <>
          <span className={styles.lockMessageClass}>{lockMessage}</span>
          <Tooltip
            placement="right-end"
            interactive={true}
            content={
              <div>
                <Trans i18nKey="admin.user-orgs.role-not-editable">
                  This user&apos;s role is not editable because it is synchronized from your auth provider. Refer to
                  the&nbsp;
                  <TextLink href={'https://grafana.com/docs/grafana/latest/auth'} external>
                    Grafana authentication docs
                  </TextLink>
                  &nbsp;for details.
                </Trans>
              </div>
            }
          >
            <div className={styles.icon}>
              <Icon name="question-circle" />
            </div>
          </Tooltip>
        </>
      ) : (
        <ConfirmButton
          confirmText={t('admin.change-org-button.confirmText-save', 'Save')}
          onClick={onChangeRoleClick}
          onCancel={onCancelClick}
          onConfirm={onOrgRoleSave}
          disabled={isExternalUser}
        >
          {t('admin.user-orgs.change-role-button', 'Change role')}
        </ConfirmButton>
      )}
    </div>
  );
}
interface ExternalUserTooltipProps {
  lockMessage?: string;
}

const ExternalUserTooltip = ({ lockMessage }: ExternalUserTooltipProps) => {
  const styles = useStyles2(getTooltipStyles);

  return (
    <div className={styles.disabledTooltip}>
      <span className={styles.lockMessageClass}>{lockMessage}</span>
      <Tooltip
        placement="right-end"
        interactive={true}
        content={
          <div>
            <Trans i18nKey="admin.user-orgs.external-user-tooltip">
              This user&apos;s built-in role is not editable because it is synchronized from your auth provider. Refer
              to the&nbsp;
              <TextLink href={'https://grafana.com/docs/grafana/latest/auth'} external>
                Grafana authentication docs
              </TextLink>
              &nbsp;for details.
            </Trans>
          </div>
        }
      >
        <Icon name="question-circle" />
      </Tooltip>
    </div>
  );
};

const getTooltipStyles = (theme: GrafanaTheme2) => ({
  disabledTooltip: css({
    display: 'flex',
  }),
  lockMessageClass: css({
    fontStyle: 'italic',
    marginLeft: '1.8rem',
    marginRight: '0.6rem',
  }),
});
