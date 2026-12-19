import { css } from '@emotion/css';
import { cloneDeep } from 'lodash';
import { useToggle } from 'react-use';

import { AppEvents, type GrafanaTheme2, type NavModelItem, PluginExtensionPoints } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, logError, renderLimitedComponents } from '@grafana/runtime';
import { Dropdown, Menu, MenuItem, ToolbarButton, useStyles2 } from '@grafana/ui';
import { SETUPGUIDE_APP_ID } from 'app/core/appPluginIds';
import { appEvents } from 'app/core/app_events';
import { contextSrv } from 'app/core/services/context_srv';
import { getFaroSessionId } from 'app/core/services/echo/backends/grafana-javascript-agent/faroSessionId';
import { clearLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { usePluginComponents } from 'app/features/plugins/extensions/usePluginComponents';

import { ThemeSelectorDrawer } from '../../ThemeSelector/ThemeSelectorDrawer';
import { enrichWithInteractionTracking } from '../MegaMenu/utils';
import { NewsContainer } from '../News/NewsDrawer';

import { TopNavBarMenu } from './TopNavBarMenu';

export interface Props {
  profileNode: NavModelItem;
  onToggleKioskMode: () => void;
}

export function ProfileButton({ profileNode, onToggleKioskMode }: Props) {
  const styles = useStyles2(getStyles);
  const node = enrichWithInteractionTracking(cloneDeep(profileNode), false);
  const [showNewsDrawer, onToggleShowNewsDrawer] = useToggle(false);
  const [showThemeDrawer, onToggleThemeDrawer] = useToggle(false);
  const { components } = usePluginComponents({
    extensionPointId: PluginExtensionPoints.UserProfileMenu,
  });

  if (!node) {
    return null;
  }

  // Read each time the menu opens, because Faro starts a new session after inactivity.
  const renderMenu = () => {
    const supportId = getFaroSessionId();
    return (
      <TopNavBarMenu node={profileNode}>
        <>
          <MenuItem icon="palette" onClick={onToggleThemeDrawer} label={t('profile.change-theme', 'Change theme')} />
          <Menu.Item
            icon="monitor"
            onClick={onToggleKioskMode}
            label={t('profile.enable-kiosk-mode', 'Enable kiosk mode')}
          />
          {config.newsFeedEnabled && (
            <MenuItem
              icon="rss"
              onClick={onToggleShowNewsDrawer}
              label={t('navigation.rss-button', 'Latest from the blog')}
            />
          )}
          {renderLimitedComponents({
            props: {},
            components,
            limit: 1,
            pluginId: SETUPGUIDE_APP_ID,
          })}
          {(supportId || !config.auth.disableSignoutMenu) && <Menu.Divider />}
          {supportId && (
            <MenuItem
              icon="copy"
              onClick={() => copySupportId(supportId)}
              label={t('profile.copy-support-id', 'Copy support ID')}
            />
          )}
          {!config.auth.disableSignoutMenu && (
            <MenuItem
              url={`${config.appSubUrl}/logout`}
              onClick={clearLoginSectionTitle}
              label={t('nav.sign-out.title', 'Sign out')}
              icon="arrow-from-right"
              target={'_self'}
            />
          )}
        </>
      </TopNavBarMenu>
    );
  };

  return (
    <>
      <Dropdown overlay={renderMenu} placement="bottom-end">
        <ToolbarButton
          className={styles.profileButton}
          imgSrc={contextSrv.user.gravatarUrl}
          imgAlt="User avatar"
          aria-label={t('navigation.profile.aria-label', 'Profile')}
        />
      </Dropdown>
      {showNewsDrawer && <NewsContainer onClose={onToggleShowNewsDrawer} />}
      {showThemeDrawer && <ThemeSelectorDrawer onClose={onToggleThemeDrawer} />}
    </>
  );
}

async function copySupportId(supportId: string) {
  try {
    await navigator.clipboard.writeText(supportId);
    appEvents.emit(AppEvents.alertSuccess, [t('profile.copy-support-id-success', 'Support ID copied to clipboard')]);
  } catch (err) {
    logError(err instanceof Error ? err : new Error('Failed to copy support ID'));
    appEvents.emit(AppEvents.alertError, [t('profile.copy-support-id-error', 'Could not copy support ID')]);
  }
}

const getStyles = (theme: GrafanaTheme2) => {
  return {
    profileButton: css({
      padding: theme.spacing(0, 0.5),
      img: {
        borderRadius: theme.shape.radius.circle,
        height: '24px',
        marginRight: 0,
        width: '24px',
      },
    }),
  };
};
