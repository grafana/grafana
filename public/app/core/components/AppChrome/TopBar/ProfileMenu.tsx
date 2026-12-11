import { cloneDeep } from 'lodash';
import { type ReactElement, type ReactNode } from 'react';
import { useToggle } from 'react-use';

import { type NavModelItem, PluginExtensionPoints } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, renderLimitedComponents } from '@grafana/runtime';
import { Dropdown, Menu, MenuItem } from '@grafana/ui';
import { type TooltipPlacement } from '@grafana/ui/internal';
import { SETUPGUIDE_APP_ID } from 'app/core/appPluginIds';
import { clearLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { usePluginComponents } from 'app/features/plugins/extensions/usePluginComponents';

import { ThemeSelectorDrawer } from '../../ThemeSelector/ThemeSelectorDrawer';
import { enrichWithInteractionTracking } from '../MegaMenu/utils';
import { NewsContainer } from '../News/NewsDrawer';

import { TopNavBarMenu } from './TopNavBarMenu';

export interface ProfileMenuProps {
  profileNode: NavModelItem;
  onToggleKioskMode: () => void;
  placement: TooltipPlacement;
  /** A line under the user in the menu header. */
  detail?: string;
  /** Items to show above the menu's own. */
  menuItems?: ReactNode;
  /** What opens the menu. */
  children: ReactElement<Record<string, unknown>>;
}

export function ProfileMenu({
  profileNode,
  onToggleKioskMode,
  placement,
  detail,
  menuItems,
  children,
}: ProfileMenuProps) {
  const node = enrichWithInteractionTracking(cloneDeep(profileNode), false);
  const [showNewsDrawer, onToggleShowNewsDrawer] = useToggle(false);
  const [showThemeDrawer, onToggleThemeDrawer] = useToggle(false);
  const { components } = usePluginComponents({
    extensionPointId: PluginExtensionPoints.UserProfileMenu,
  });

  if (!node) {
    return null;
  }

  const renderMenu = () => (
    <TopNavBarMenu node={profileNode} detail={detail}>
      <>
        {menuItems}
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
        {!config.auth.disableSignoutMenu && (
          <>
            <Menu.Divider />
            <MenuItem
              url={`${config.appSubUrl}/logout`}
              onClick={clearLoginSectionTitle}
              label={t('nav.sign-out.title', 'Sign out')}
              icon="arrow-from-right"
              target={'_self'}
            />
          </>
        )}
      </>
    </TopNavBarMenu>
  );

  return (
    <>
      <Dropdown overlay={renderMenu} placement={placement}>
        {children}
      </Dropdown>
      {showNewsDrawer && <NewsContainer onClose={onToggleShowNewsDrawer} />}
      {showThemeDrawer && <ThemeSelectorDrawer onClose={onToggleThemeDrawer} />}
    </>
  );
}
