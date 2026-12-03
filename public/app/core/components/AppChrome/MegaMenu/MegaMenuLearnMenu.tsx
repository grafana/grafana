import { locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Dropdown, Menu, MenuItem } from '@grafana/ui';
import { type TooltipPlacement } from '@grafana/ui/internal';
import { KNOWLEDGEBASE_APP_ID, PATHFINDER_APP_ID } from 'app/core/appPluginIds';
import { useSelector } from 'app/types/store';

import {
  getInteractiveLearningPluginId,
  useExtensionSidebarContext,
} from '../ExtensionSidebar/ExtensionSidebarProvider';
import { TopNavBarMenu } from '../TopBar/TopNavBarMenu';
import { useHelpNode } from '../TopBar/useHelpNode';

import { MegaMenuFooterRow } from './MegaMenuFooterRow';
import { KNOWLEDGEBASE_NAV_ID } from './utils';

const DOCS_AND_SUPPORT_IDS = ['documentation', 'support'];

export function MegaMenuLearnMenu({ placement = 'top-start' }: { placement?: TooltipPlacement }) {
  const helpNode = useHelpNode();
  const { availableComponents } = useExtensionSidebarContext();
  const hasKnowledgeBase = useSelector((state) => Boolean(state.navIndex[KNOWLEDGEBASE_NAV_ID]));
  const hasPathfinder = getInteractiveLearningPluginId(availableComponents) !== undefined;

  if (!helpNode) {
    return null;
  }

  const helpItems = helpNode.children ?? [];
  const docsAndSupport = DOCS_AND_SUPPORT_IDS.flatMap((id) => helpItems.filter((item) => item.id === id));
  const otherItems = helpItems.filter((item) => !DOCS_AND_SUPPORT_IDS.includes(item.id ?? ''));
  const appUrl = (appId: string, path = '') => locationUtil.assureBaseUrl(`/a/${appId}${path}`);

  const renderHelpItem = (item: (typeof helpItems)[number]) =>
    item.url ? (
      <MenuItem url={item.url} label={item.text} icon={item.icon} target={item.target} key={item.id} />
    ) : (
      <MenuItem icon={item.icon} onClick={item.onClick} label={item.text} key={item.id} />
    );

  const renderMenu = () => (
    <TopNavBarMenu node={{ ...helpNode, text: t('navigation.megamenu.learn', 'Learn'), children: [] }}>
      <>
        {hasPathfinder && (
          <>
            <MenuItem
              url={appUrl(PATHFINDER_APP_ID)}
              label={t('navigation.megamenu.interactive-learning', 'Interactive Learning')}
              icon="book-open"
            />
            <MenuItem
              url={appUrl(PATHFINDER_APP_ID, '/browse?view=all')}
              label={t('navigation.megamenu.my-learning', 'My Learning')}
              icon="graduation-cap"
            />
          </>
        )}
        {hasKnowledgeBase && (
          <MenuItem
            url={appUrl(KNOWLEDGEBASE_APP_ID)}
            label={t('navigation.megamenu.knowledge-base', 'Knowledge Base')}
            icon="document-info"
          />
        )}
        {(hasPathfinder || hasKnowledgeBase) && <Menu.Divider />}
        {docsAndSupport.map(renderHelpItem)}
        {otherItems.length > 0 && <Menu.Divider />}
        {otherItems.map(renderHelpItem)}
      </>
    </TopNavBarMenu>
  );

  return (
    <Dropdown overlay={renderMenu} placement={placement}>
      <MegaMenuFooterRow icon="question-circle" label={t('navigation.megamenu.learn', 'Learn')} />
    </Dropdown>
  );
}
