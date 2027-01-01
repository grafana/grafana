import { selectors } from '@grafana/e2e-selectors';
import { Trans, t } from '@grafana/i18n';
import { Box, Button, Field, FieldSet, Icon, Input, Tooltip } from '@grafana/ui';
import { Form } from 'app/core/components/Form/Form';
import config from 'app/core/config';
import { type UserDTO } from 'app/types/user';

import { type ProfileUpdateFields } from './types';

interface Props {
  user: UserDTO | null;
  isSavingUser: boolean;
  updateProfile: (payload: ProfileUpdateFields) => void;
}

const { disableLoginForm } = config;

const UserProfileEditForm = ({ user, isSavingUser, updateProfile }: Props) => {
  const onSubmitProfileUpdate = (data: ProfileUpdateFields) => {
    updateProfile(data);
  };

  // check if authLabels is longer than 0 otherwise false
  const isExternalUser: boolean = (user && user.isExternal) ?? false;
  let authSource = isExternalUser && user && user.authLabels ? user.authLabels[0] : '';
  if (user?.isProvisioned) {
    authSource = 'SCIM';
  }
  const lockMessage = authSource ? ` (Synced via ${authSource})` : '';
  const disabledEdit = disableLoginForm || isExternalUser;

  return (
    <Form onSubmit={onSubmitProfileUpdate} validateOn="onBlur">
      {({ register, errors }) => {
        return (
          <>
            <FieldSet>
              <Box display="flex" direction="column" gap={2} paddingBottom={2}>
                <Field
                  noMargin
                  label={t('user-profile.fields.name-label', 'Name') + lockMessage}
                  invalid={!!errors.name}
                  error={<Trans i18nKey="user-profile.fields.name-error">Name is required</Trans>}
                  disabled={disabledEdit}
                >
                  <Input
                    {...register('name', { required: true })}
                    id="edit-user-profile-name"
                    placeholder={t('user-profile.fields.name-label', 'Name')}
                    defaultValue={user?.name ?? ''}
                    suffix={<InputSuffix />}
                  />
                </Field>

                <Field
                  noMargin
                  label={t('user-profile.fields.email-label', 'Email') + lockMessage}
                  invalid={!!errors.email}
                  error={<Trans i18nKey="user-profile.fields.email-error">Email is required</Trans>}
                  disabled={disabledEdit}
                >
                  <Input
                    {...register('email', { required: true })}
                    id="edit-user-profile-email"
                    placeholder={t('user-profile.fields.email-label', 'Email')}
                    defaultValue={user?.email ?? ''}
                    suffix={<InputSuffix />}
                  />
                </Field>

                <Field
                  noMargin
                  label={t('user-profile.fields.username-label', 'Username') + lockMessage}
                  disabled={disabledEdit}
                >
                  <Input
                    {...register('login')}
                    id="edit-user-profile-username"
                    defaultValue={user?.login ?? ''}
                    placeholder={t('user-profile.fields.username-label', 'Username') + lockMessage}
                    suffix={<InputSuffix />}
                  />
                </Field>
              </Box>
            </FieldSet>
            <Button
              variant="primary"
              disabled={isSavingUser || disabledEdit}
              data-testid={selectors.components.UserProfile.profileSaveButton}
              type="submit"
            >
              <Trans i18nKey="common.save">Save</Trans>
            </Button>
          </>
        );
      }}
    </Form>
  );
};

export default UserProfileEditForm;

const InputSuffix = () => {
  const lockedLabel = t(
    'profile.input-suffix.content-login-details-locked-because-managed-another',
    'Login details locked because they are managed in another system.'
  );
  return disableLoginForm ? (
    <Tooltip content={lockedLabel}>
      <Icon name="lock" aria-label={lockedLabel} />
    </Tooltip>
  ) : null;
};
