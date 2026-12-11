import { css } from '@emotion/css';

import { type GrafanaTheme2, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { MenuItem, useStyles2 } from '@grafana/ui';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { NavID } from 'app/core/navtree/constants';
import { contextSrv } from 'app/core/services/context_srv';
import { useSelector } from 'app/types/store';

import { useOrganizations } from '../OrganizationSwitcher/useOrganizations';
import { ProfileMenu } from '../TopBar/ProfileMenu';

import { MegaMenuFooterRow } from './MegaMenuFooterRow';
import { MegaMenuLearnMenu } from './MegaMenuLearnMenu';

export function MegaMenuUtilityFooter() {
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const adminNode = useSelector((state) => state.navIndex[NavID.cfg]);
  const profileNode = useSelector((state) => state.navIndex['profile']);
  // The mega menu header's organization switcher moves into the profile menu
  const { orgs, switchOrganization } = useOrganizations();
  const hasSeveralOrgs = orgs.length > 1;
  const userName = contextSrv.user.name || contextSrv.user.login;
  const currentOrgName = orgs.find((org) => org.orgId === contextSrv.user.orgId)?.name ?? contextSrv.user.orgName;

  return (
    <div className={styles.container}>
      {adminNode && (
        <MegaMenuFooterRow
          icon="cog"
          label={t('navigation.megamenu.admin', 'Admin')}
          onClick={() => locationService.push(locationUtil.stripBaseFromUrl(adminNode.url ?? '/admin'))}
        />
      )}
      <MegaMenuLearnMenu />
      {contextSrv.isSignedIn && profileNode && (
        <ProfileMenu
          profileNode={profileNode}
          onToggleKioskMode={chrome.onToggleKioskMode}
          placement="right-end"
          detail={hasSeveralOrgs ? currentOrgName : undefined}
          menuItems={
            hasSeveralOrgs && (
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
            )
          }
        >
          <MegaMenuFooterRow
            imgSrc={contextSrv.user.gravatarUrl}
            label={userName}
            aria-label={t('navigation.profile.tooltip', 'Profile: {{name}}', { name: userName })}
          />
        </ProfileMenu>
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    display: 'flex',
    flexDirection: 'column',
    flexShrink: 0,
    gap: theme.spacing(0.25),
    // Lines the icons and labels up with the navigation rows
    padding: theme.spacing(0, 0.5, 1),
  }),
});
