import { connect, type ConnectedProps } from 'react-redux';
import { t } from '@grafana/i18n';
import { useMount } from 'react-use';

import { Page } from 'app/core/components/Page/Page';
import { type StoreState } from 'app/types/store';

import { ChangePasswordForm } from './ChangePasswordForm';
import { changePassword, loadUser } from './state/actions';

export interface OwnProps {}

function mapStateToProps(state: StoreState) {
  const userState = state.user;
  const { isUpdating, user } = userState;
  return {
    isUpdating,
    user,
    // Stacks that manage passwords elsewhere (Grafana Cloud) have no Change password menu entry.
    hasNavEntry: Boolean(state.navIndex['profile/password']),
  };
}

const mapDispatchToProps = {
  loadUser,
  changePassword,
};

const connector = connect(mapStateToProps, mapDispatchToProps);

export type Props = OwnProps & ConnectedProps<typeof connector>;

export function ChangePasswordPage({ loadUser, isUpdating, user, changePassword, hasNavEntry }: Props) {
  useMount(() => loadUser());

  // Without its own menu entry the page would be titled Page not found above its own content, so
  // title it under Profile instead.
  const nav = hasNavEntry
    ? { navId: 'profile/password' }
    : { navId: 'profile', pageNav: { text: t('nav.profile/password.title', 'Change password') } };

  return (
    <Page {...nav}>
      <Page.Contents isLoading={!Boolean(user)}>
        {user ? (
          <>
            <ChangePasswordForm user={user} onChangePassword={changePassword} isSaving={isUpdating} />
          </>
        ) : null}
      </Page.Contents>
    </Page>
  );
}

export default connector(ChangePasswordPage);
