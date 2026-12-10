import { css } from '@emotion/css';
import { useId } from 'react';

import { useAssistant } from '@grafana/assistant';
import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagDashboardNotebookCreatePage } from '@grafana/runtime/internal';
import { Dropdown, Menu, Sidebar, useStyles2, useTheme2 } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';

import { NotebookAnalytics } from '../analytics/main';
import { NOTEBOOK_EXPORT_DESTINATION, NOTEBOOK_EXPORT_SOURCE } from '../analytics/types';
import { type Spec as NotebookSpec } from '../types';

import { type NotebookPageKind, notebookPageAssistantProps } from './openNotebookAsPage';

interface Props {
  uid: string;
  getSpec: () => Promise<NotebookSpec>;
  /** Saves edits still on autosave's debounce: the Skill reads the notebook back from the server. */
  flushPendingChanges: () => Promise<void>;
}

/**
 * "Create page with Assistant" in the notebook's right-hand sidebar, opening a menu with one entry
 * per kind of Page. Offered from the notebook page only, not the list's row menu. Must render
 * inside a Sidebar.Toolbar.
 */
export function NotebookCreatePageButton({ uid, getSpec, flushPendingChanges }: Props) {
  const notifyApp = useAppNotification();
  const createPageEnabled = useFlagDashboardNotebookCreatePage();
  const { isAvailable: assistantAvailable, openAssistant } = useAssistant();
  // The gradient is an SVG id the icon refers to, so it has to be unique on the page and safe inside url().
  const gradientId = `notebook-create-page-gradient-${useId().replace(/[^\w-]/g, '')}`;
  const styles = useStyles2(getStyles, gradientId);

  if (!createPageEnabled || !assistantAvailable || !openAssistant) {
    return null;
  }

  const onCreatePage = async (kind: NotebookPageKind) => {
    try {
      await flushPendingChanges();
      const spec = await getSpec();
      openAssistant(notebookPageAssistantProps(uid, spec, kind));
      NotebookAnalytics.exported(uid, NOTEBOOK_EXPORT_DESTINATION.PAGE, NOTEBOOK_EXPORT_SOURCE.NOTEBOOK_TOOLBAR);
    } catch (error) {
      notifyApp.error(t('notebooks.export.error', 'Failed to export notebook'));
    }
  };

  const menu = (
    <Menu>
      <Menu.Item
        label={t('notebooks.create-page.presentation', 'Create page as a presentation')}
        onClick={() => onCreatePage('presentation')}
      />
      <Menu.Item
        label={t('notebooks.create-page.exec-summary', 'Create page as an executive summary')}
        onClick={() => onCreatePage('exec-summary')}
      />
    </Menu>
  );

  return (
    // Sidebar.Button takes an icon name only, so the gradient is applied from a wrapper that takes no space.
    // The Dropdown sits inside it, because it places its menu from its child's box, which this wrapper doesn't have.
    <div className={styles.gradientIcon}>
      <PageIconGradient id={gradientId} />
      <Dropdown overlay={menu} placement="left-start">
        <Sidebar.Button
          icon="pages"
          title={t('notebooks.create-page.title', 'Create page')}
          tooltip={t('notebooks.create-page.menu', 'Create page with Assistant')}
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
