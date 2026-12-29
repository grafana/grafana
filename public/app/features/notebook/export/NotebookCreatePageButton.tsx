import { useRef } from 'react';

import { useAssistant } from '@grafana/assistant';
import { t } from '@grafana/i18n';
import { useFlagDashboardNotebookCreatePage } from '@grafana/runtime/internal';
import { Dropdown, Menu, Sidebar } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';

import { NotebookAnalytics } from '../analytics/main';
import {
  NOTEBOOK_EXPORT_DESTINATION,
  NOTEBOOK_EXPORT_PAGE_KIND,
  NOTEBOOK_EXPORT_SOURCE,
  type NotebookExportPageKind,
} from '../analytics/types';
import { type Spec as NotebookSpec } from '../types';

import { PagesIcon } from './PagesIcon';
import { type NotebookPageKind, notebookPageAssistantProps } from './openNotebookAsPage';

function exportPageKind(kind: NotebookPageKind): NotebookExportPageKind {
  switch (kind) {
    case 'presentation':
      return NOTEBOOK_EXPORT_PAGE_KIND.PRESENTATION;
    case 'exec-summary':
      return NOTEBOOK_EXPORT_PAGE_KIND.EXEC_SUMMARY;
  }
}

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
  const creating = useRef(false);

  if (!createPageEnabled || !assistantAvailable || !openAssistant) {
    return null;
  }

  const onCreatePage = async (kind: NotebookPageKind) => {
    // The menu can be reopened while the save is awaited; a second choice would send a second prompt.
    if (creating.current) {
      return;
    }
    creating.current = true;
    try {
      await createPage(kind);
    } finally {
      creating.current = false;
    }
  };

  const createPage = async (kind: NotebookPageKind) => {
    // Its own handling: a failed save is not a failed page creation, and the reader needs to know their latest
    // edits are not in the notebook the Skill would read.
    try {
      await flushPendingChanges();
    } catch (error) {
      notifyApp.error(
        t('notebooks.create-page.save-error', 'Your latest changes could not be saved, so the page was not created')
      );
      return;
    }

    try {
      const spec = await getSpec();
      openAssistant(notebookPageAssistantProps(uid, spec, kind));
      NotebookAnalytics.exported(
        uid,
        NOTEBOOK_EXPORT_DESTINATION.PAGE,
        NOTEBOOK_EXPORT_SOURCE.NOTEBOOK_TOOLBAR,
        exportPageKind(kind)
      );
    } catch (error) {
      notifyApp.error(t('notebooks.create-page.error', 'Failed to create page'));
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
    <Dropdown overlay={menu} placement="left-start">
      <Sidebar.Button
        icon={<PagesIcon />}
        title={t('notebooks.create-page.title', 'Page')}
        tooltip={t('notebooks.create-page.menu', 'Create page with Assistant')}
      />
    </Dropdown>
  );
}
