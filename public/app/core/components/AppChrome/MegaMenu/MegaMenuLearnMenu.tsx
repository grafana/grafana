import { locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Dropdown, Menu, MenuItem } from '@grafana/ui';
import { KNOWLEDGEBASE_APP_ID, PATHFINDER_APP_ID } from 'app/core/appPluginIds';
import { useSelector } from 'app/types/store';

import {
  getInteractiveLearningPluginId,
  useExtensionSidebarContext,
} from '../ExtensionSidebar/ExtensionSidebarProvider';
import { NavMenuItem, TopNavBarMenu } from '../TopBar/TopNavBarMenu';
import { useHelpNode } from '../TopBar/useHelpNode';

import { MegaMenuFooterRow } from './MegaMenuFooterRow';
import { KNOWLEDGEBASE_NAV_ID } from './utils';

const DOCS_AND_SUPPORT_IDS = ['documentation', 'support'];

export function MegaMenuLearnMenu() {
  const helpNode = useHelpNode();
  const { availableComponents } = useExtensionSidebarContext();
  const hasKnowledgeBase = useSelector((state) => Boolean(state.navIndex[KNOWLEDGEBASE_NAV_ID]));
  const pathfinderId = getInteractiveLearningPluginId(availableComponents);

  const helpItems = helpNode?.children ?? [];
  const docsAndSupport = DOCS_AND_SUPPORT_IDS.flatMap((id) => helpItems.filter((item) => item.id === id));
  const otherItems = helpItems.filter((item) => !DOCS_AND_SUPPORT_IDS.includes(item.id ?? ''));
  const hasLearningApps = Boolean(pathfinderId) || hasKnowledgeBase;
  const appUrl = (appId: string, path = '') => locationUtil.assureBaseUrl(`/a/${appId}${path}`);

  if (!hasLearningApps && helpItems.length === 0) {
    return null;
  }

  const renderMenu = () => (
    <TopNavBarMenu node={{ id: 'learn', text: t('navigation.megamenu.learn', 'Learn') }}>
      <>
        {pathfinderId && (
          <>
            <MenuItem
              url={appUrl(pathfinderId)}
              label={t('navigation.megamenu.interactive-learning', 'Interactive Learning')}
              icon="book-open"
            />
            {pathfinderId === PATHFINDER_APP_ID && (
              <MenuItem
                url={appUrl(pathfinderId, '/browse?view=all')}
                label={t('navigation.megamenu.my-learning', 'My Learning')}
                icon="graduation-cap"
              />
            )}
          </>
        )}
        {hasKnowledgeBase && (
          <MenuItem
            url={appUrl(KNOWLEDGEBASE_APP_ID)}
            label={t('navigation.megamenu.knowledge-base', 'Knowledge Base')}
            icon="document-info"
          />
        )}
        {hasLearningApps && docsAndSupport.length > 0 && <Menu.Divider />}
        {docsAndSupport.map((item) => (
          <NavMenuItem item={item} key={item.id} />
        ))}
        {otherItems.length > 0 && (hasLearningApps || docsAndSupport.length > 0) && <Menu.Divider />}
        {otherItems.map((item) => (
          <NavMenuItem item={item} key={item.id} />
        ))}
      </>
    </TopNavBarMenu>
  );

  return (
    <Dropdown overlay={renderMenu} placement="right-end">
      <MegaMenuFooterRow icon="question-circle" label={t('navigation.megamenu.learn', 'Learn')} />
    </Dropdown>
  );
}
