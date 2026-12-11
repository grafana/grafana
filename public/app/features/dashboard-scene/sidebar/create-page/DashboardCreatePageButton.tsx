import { css } from '@emotion/css';
import { useId } from 'react';

import { useAssistant } from '@grafana/assistant';
import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagDashboardCreatePage } from '@grafana/runtime/internal';
import { Dropdown, Menu, Sidebar, useStyles2, useTheme2 } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';

import { type DashboardScene } from '../../scene/DashboardScene';
import { DashboardInteractions } from '../../utils/interactions';

import { dashboardPageAssistantProps } from './openDashboardAsPage';
import { type DashboardPageKind, PAGES_CREATE_ACTION } from './types';

interface Props {
  dashboard: DashboardScene;
}

export function DashboardCreatePageButton(props: Props) {
  const isFlagEnabled = useFlagDashboardCreatePage();
  return isFlagEnabled ? <CreatePageButton {...props} /> : null;
}

function CreatePageButton({ dashboard }: Props) {
  const { isAvailable, openAssistant } = useAssistant();
  const { uid, meta, body } = dashboard.useState();
  const notifyApp = useAppNotification();
  // The gradient is an SVG id the icon refers to, so it has to be unique on the page and safe inside url().
  const gradientId = `dashboard-create-page-gradient-${useId().replace(/[^\w-]/g, '')}`;
  const styles = useStyles2(getStyles, gradientId);

  const canCreate =
    isAvailable &&
    Boolean(openAssistant) &&
    canCreatePages() &&
    Boolean(uid) &&
    !meta.isSnapshot &&
    !meta.isEmbedded &&
    body.getVizPanels().length > 0;

  if (!canCreate || !openAssistant) {
    return null;
  }

  const onCreatePage = (kind: DashboardPageKind) => {
    try {
      openAssistant(dashboardPageAssistantProps(dashboard, kind));
      DashboardInteractions.createPageClicked({ kind });
    } catch (error) {
      notifyApp.error(t('dashboard.sidebar.create-page.error', 'Could not open Grafana Assistant'));
    }
  };

  const menu = (
    <Menu>
      <Menu.Item
        label={t('dashboard.sidebar.create-page.presentation', 'Presentation')}
        icon="presentation-play"
        onClick={() => onCreatePage('presentation')}
      />
      <Menu.Item
        label={t('dashboard.sidebar.create-page.exec-summary', 'Executive summary')}
        icon="file-alt"
        onClick={() => onCreatePage('exec-summary')}
      />
    </Menu>
  );

  return (
    // Sidebar.Button lets a className replace its own, so the gradient is applied from a wrapper that takes no space.
    // The Dropdown sits inside it, because it places its menu from its child's box, which this wrapper doesn't have.
    <div className={styles.gradientIcon}>
      <PageIconGradient id={gradientId} />
      <Dropdown overlay={menu} placement="left-start">
        <Sidebar.Button
          icon="pages"
          title={t('dashboard.sidebar.create-page.title', 'Page')}
          tooltip={t('dashboard.sidebar.create-page.tooltip', 'Create a page')}
        />
      </Dropdown>
    </div>
  );
}

/** The orange to purple gradient of the Assistant's Chat button, so the button reads as an Assistant action. */
function PageIconGradient({ id }: { id: string }) {
  const theme = useTheme2();

  return (
    <svg width="0" height="0" className={hiddenSvg} aria-hidden focusable="false">
      <defs>
        <linearGradient id={id} gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="24" y2="24">
          <stop offset="0%" stopColor={theme.visualization.getColorByName('orange')} />
          <stop offset="80%" stopColor={theme.visualization.getColorByName('dark-purple')} />
        </linearGradient>
      </defs>
    </svg>
  );
}

const hiddenSvg = css({ position: 'absolute' });

function getStyles(_theme: GrafanaTheme2, gradientId: string) {
  return {
    gradientIcon: css({
      display: 'contents',
      // The icon draws some shapes as outlines and some as fills, both in the text colour.
      '& svg [stroke="currentColor"]': { stroke: `url(#${gradientId})` },
      '& svg [fill="currentColor"]': { fill: `url(#${gradientId})` },
    }),
  };
}

function canCreatePages(): boolean {
  return contextSrv.isSignedIn && contextSrv.hasPermission(PAGES_CREATE_ACTION);
}
