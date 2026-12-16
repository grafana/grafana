import { type IconName, locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Dropdown, Menu } from '@grafana/ui';
import { KNOWLEDGEBASE_APP_ID, PATHFINDER_APP_ID } from 'app/core/appPluginIds';
import { useSelector } from 'app/types/store';

import {
  getInteractiveLearningPluginId,
  useExtensionSidebarContext,
} from '../ExtensionSidebar/ExtensionSidebarProvider';
import { NavMenuItem, TopNavBarMenu } from '../TopBar/TopNavBarMenu';
import { useHelpNode } from '../TopBar/useHelpNode';

import { MegaMenuFooterRow } from './MegaMenuFooterRow';
import { KNOWLEDGEBASE_NAV_ID, enrichWithInteractionTracking } from './utils';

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
  const appItem = (id: string, text: string, icon: IconName, appId: string, path = '') => (
    <NavMenuItem
      key={id}
      item={enrichWithInteractionTracking(
        { id, text, icon, url: locationUtil.assureBaseUrl(`/a/${appId}${path}`) },
        false
      )}
    />
  );

  if (!hasLearningApps && helpItems.length === 0) {
    return null;
  }

  const renderMenu = () => (
    <TopNavBarMenu node={{ id: 'learn', text: t('navigation.megamenu.learn', 'Learn') }}>
      <>
        {pathfinderId && (
          <>
            {appItem(
              'interactive-learning',
              t('navigation.megamenu.interactive-learning', 'Interactive Learning'),
              'book-open',
              pathfinderId
            )}
            {pathfinderId === PATHFINDER_APP_ID &&
              appItem(
                'my-learning',
                t('navigation.megamenu.my-learning', 'My Learning'),
                'graduation-cap',
                pathfinderId,
                '/browse?view=all'
              )}
          </>
        )}
        {hasKnowledgeBase &&
          appItem(
            'knowledge-base',
            t('navigation.megamenu.knowledge-base', 'Knowledge Base'),
            'document-info',
            KNOWLEDGEBASE_APP_ID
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
