import { useAssistant } from '@grafana/assistant';
import { t } from '@grafana/i18n';
import { useFlagDashboardCreatePage } from '@grafana/runtime/internal';
import { Dropdown, Menu, Sidebar } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { PagesIcon } from 'app/features/notebook/export/PagesIcon';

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

  const onCreatePage = async (kind: DashboardPageKind) => {
    try {
      openAssistant(await dashboardPageAssistantProps(dashboard, kind));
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
    <Dropdown overlay={menu} placement="left-start">
      <Sidebar.Button
        icon={<PagesIcon />}
        title={t('dashboard.sidebar.create-page.title', 'Page')}
        tooltip={t('dashboard.sidebar.create-page.tooltip', 'Create a page')}
      />
    </Dropdown>
  );
}

function canCreatePages(): boolean {
  return contextSrv.isSignedIn && contextSrv.hasPermission(PAGES_CREATE_ACTION);
}
