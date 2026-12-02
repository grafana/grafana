import { css } from '@emotion/css';

import { type GrafanaTheme2, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { ToolbarButton, useStyles2 } from '@grafana/ui';
import { useGrafana } from 'app/core/context/GrafanaContext';
import { contextSrv } from 'app/core/services/context_srv';
import { useSelector } from 'app/types/store';

import { LazyFeatureControlButton } from '../FeatureControl/LazyFeatureControl';
import { HelpTopBarButton } from '../TopBar/HelpTopBarButton';
import { ProfileButton } from '../TopBar/ProfileButton';

export function MegaMenuUtilityFooter() {
  const styles = useStyles2(getStyles);
  const { chrome } = useGrafana();
  const adminNode = useSelector((state) => state.navIndex['cfg']);
  const profileNode = useSelector((state) => state.navIndex['profile']);

  return (
    <div className={styles.container}>
      {adminNode && (
        <ToolbarButton
          iconOnly
          icon="cog"
          aria-label={t('navigation.megamenu.administration', 'Administration')}
          tooltip={t('navigation.megamenu.administration', 'Administration')}
          onClick={() => locationService.push(locationUtil.stripBaseFromUrl(adminNode.url ?? '/admin'))}
        />
      )}
      <HelpTopBarButton isSmallScreen placement="top-start" />
      <LazyFeatureControlButton />
      {contextSrv.isSignedIn && profileNode && (
        <div className={styles.profile}>
          <ProfileButton profileNode={profileNode} onToggleKioskMode={chrome.onToggleKioskMode} placement="top-end" />
        </div>
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    alignItems: 'center',
    display: 'flex',
    gap: theme.spacing(0.5),
    width: '100%',
  }),
  profile: css({
    marginLeft: 'auto',
  }),
});
