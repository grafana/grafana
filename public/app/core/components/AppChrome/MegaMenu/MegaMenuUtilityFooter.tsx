import { css } from '@emotion/css';

import { type GrafanaTheme2, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { useStyles2 } from '@grafana/ui';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { contextSrv } from 'app/core/services/context_srv';
import { useSelector } from 'app/types/store';

import { LazyFeatureControlButton } from '../FeatureControl/LazyFeatureControl';
import { ProfileButton } from '../TopBar/ProfileButton';

import { MegaMenuFooterRow } from './MegaMenuFooterRow';
import { MegaMenuLearnMenu } from './MegaMenuLearnMenu';

export function MegaMenuUtilityFooter() {
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const adminNode = useSelector((state) => state.navIndex['cfg']);
  const profileNode = useSelector((state) => state.navIndex['profile']);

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
      {/* Feature control, when it shows, is an icon at the end of the Profile row */}
      <div className={styles.profileRow}>
        {contextSrv.isSignedIn && profileNode && (
          <div className={styles.profile}>
            <ProfileButton
              profileNode={profileNode}
              onToggleKioskMode={chrome.onToggleKioskMode}
              placement="right-end"
              rowLabel={t('navigation.megamenu.profile', 'Profile')}
            />
          </div>
        )}
        <LazyFeatureControlButton />
      </div>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(0.25),
    // Lines the icons and labels up with the navigation rows, inside the footer's own horizontal padding
    margin: theme.spacing(0, -1.5),
    width: `calc(100% + ${theme.spacing(3)})`,
  }),
  profileRow: css({
    alignItems: 'center',
    display: 'flex',
    // Keeps the icon clear of the footer's edge, which the container's negative margin pulls it towards
    paddingRight: theme.spacing(1.5),
  }),
  profile: css({
    flex: 1,
    minWidth: 0,
  }),
});
