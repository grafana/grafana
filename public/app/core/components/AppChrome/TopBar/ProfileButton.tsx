import { css } from '@emotion/css';
import { cloneDeep } from 'lodash';
import { useToggle } from 'react-use';

import { type GrafanaTheme2, type NavModelItem, PluginExtensionPoints } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, renderLimitedComponents } from '@grafana/runtime';
import { useFlagGrafanaMoveTopNavToMegaMenu } from '@grafana/runtime/internal';
import { Dropdown, Menu, MenuItem, ToolbarButton, useStyles2 } from '@grafana/ui';
import { type TooltipPlacement } from '@grafana/ui/internal';
import { SETUPGUIDE_APP_ID } from 'app/core/appPluginIds';
import { contextSrv } from 'app/core/services/context_srv';
import { clearLoginSectionTitle } from 'app/core/services/loginSectionTitle';
import { usePluginComponents } from 'app/features/plugins/extensions/usePluginComponents';

import { ThemeSelectorDrawer } from '../../ThemeSelector/ThemeSelectorDrawer';
import { MegaMenuFooterRow } from '../MegaMenu/MegaMenuFooterRow';
import { enrichWithInteractionTracking } from '../MegaMenu/utils';
import { NewsContainer } from '../News/NewsDrawer';
import { useOrganizations } from '../OrganizationSwitcher/useOrganizations';

import { TopNavBarMenu } from './TopNavBarMenu';

export interface Props {
  profileNode: NavModelItem;
  onToggleKioskMode: () => void;
  placement?: TooltipPlacement;
  /** Renders the trigger as a labelled row, for the mega menu footer, in place of the toolbar button. */
  rowLabel?: string;
}

export function ProfileButton({ profileNode, onToggleKioskMode, placement = 'bottom-end', rowLabel }: Props) {
  const styles = useStyles2(getStyles);
  const node = enrichWithInteractionTracking(cloneDeep(profileNode), false);
  const [showNewsDrawer, onToggleShowNewsDrawer] = useToggle(false);
  const [showThemeDrawer, onToggleThemeDrawer] = useToggle(false);
  // With the profile in the mega menu the menu holds the organization switcher, which the mega menu header shows otherwise
  const moveTopNavToMegaMenu = useFlagGrafanaMoveTopNavToMegaMenu();
  const { orgs, switchOrganization } = useOrganizations({ enabled: moveTopNavToMegaMenu });
  const hasSeveralOrgs = moveTopNavToMegaMenu && orgs.length > 1;
  const currentOrgName = hasSeveralOrgs
    ? (orgs.find((org) => org.orgId === contextSrv.user.orgId)?.name ?? contextSrv.user.orgName)
    : undefined;
  const { components } = usePluginComponents({
    extensionPointId: PluginExtensionPoints.UserProfileMenu,
  });

  if (!node) {
    return null;
  }

  const renderMenu = () => (
    <TopNavBarMenu node={profileNode} detail={currentOrgName}>
      <>
        {hasSeveralOrgs && (
          <MenuItem
            icon="building"
            label={t('navigation.profile.switch-organization', 'Switch organization')}
            childItems={orgs.map((org) => (
              <MenuItem
                key={org.orgId}
                label={org.name}
                description={org.role}
                active={org.orgId === contextSrv.user.orgId}
                onClick={() => switchOrganization(org)}
              />
            ))}
          />
        )}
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
        {rowLabel ? (
          <MegaMenuFooterRow imgSrc={contextSrv.user.gravatarUrl} label={rowLabel} />
        ) : (
          <ToolbarButton
            className={styles.profileButton}
            imgSrc={contextSrv.user.gravatarUrl}
            imgAlt="User avatar"
            aria-label={t('navigation.profile.aria-label', 'Profile')}
            tooltip={
              moveTopNavToMegaMenu
                ? t('navigation.profile.tooltip', 'Profile: {{name}}', {
                    name: contextSrv.user.name || contextSrv.user.login,
                  })
                : undefined
            }
          />
        )}
      </Dropdown>
      {showNewsDrawer && <NewsContainer onClose={onToggleShowNewsDrawer} />}
      {showThemeDrawer && <ThemeSelectorDrawer onClose={onToggleThemeDrawer} />}
    </>
  );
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
