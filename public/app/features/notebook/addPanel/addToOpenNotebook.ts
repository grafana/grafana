import { createElement } from 'react';

import { t } from '@grafana/i18n';
import { createErrorNotification, createSuccessNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { dispatch } from 'app/store/store';

import { NotebookAnalytics } from '../analytics/main';
import { NOTEBOOK_ADD_TARGET, type NotebookEntryPoint } from '../analytics/types';
import { AddedToNotebookToastActions } from '../sidePanel/AddedToNotebookToastActions';
import { getBlankSidePanelNotebook } from '../sidePanel/openSidePanelNotebook';
import { type PanelElement } from '../types';
import { loadSourceForEntryPoint, notebookEditHref } from '../urls';

import {
  addPanelErrorMessage,
  addPanelFailureReason,
  addToExistingNotebook,
  addToUnsavedNotebook,
  createNotebookWithContent,
} from './addPanelToNotebook';
import { shouldLockCapturedTimeRange, withCapturedTimeRange, type CapturedTimeRange } from './capturedTimeRange';

interface Params {
  buildPanel: () => Promise<PanelElement>;
  capturedTimeRange: CapturedTimeRange;
  isLibraryPanel: boolean;
  entryPoint: NotebookEntryPoint;
  /**
   * The notebook to add to, `{ newTitle }` to start one with this panel in it, or `{ blank }` for the
   * sidebar's blank notebook, which this add creates.
   */
  open: { uid: string; title: string } | { newTitle: string } | { blank: true };
}

/**
 * The one-click path to a notebook that is already open: no picker, no modal. Mirrors the modal's
 * submit so the two cannot drift — the time range is locked by the same rule the modal defaults to.
 */
export async function addPanelToOpenNotebook({
  buildPanel,
  capturedTimeRange,
  isLibraryPanel,
  entryPoint,
  open,
}: Params): Promise<void> {
  const lockTimeRange = shouldLockCapturedTimeRange(capturedTimeRange);
  let panelWasBuilt = false;

  try {
    const built = await buildPanel();
    panelWasBuilt = true;
    const panel = lockTimeRange ? withCapturedTimeRange(built, capturedTimeRange) : built;

    const cells = [{ kind: 'panel' as const, panel, isLibraryPanel }];
    const added = await addCells(open, cells, entryPoint, lockTimeRange);
    const panelTitle = panel.spec.title;

    dispatch(
      notifyApp(
        createSuccessNotification(
          panelTitle
            ? t('notebooks.add-panel.success-named', 'Added "{{panel}}" to "{{title}}"', {
                panel: panelTitle,
                title: added.title,
                interpolation: { escapeValue: false },
              })
            : t('notebooks.add-panel.success', 'Panel added to {{title}}', {
                title: added.title,
                interpolation: { escapeValue: false },
              }),
          '',
          undefined,
          createElement(AddedToNotebookToastActions, {
            uid: added.uid,
            href: notebookEditHref(added.uid, loadSourceForEntryPoint(entryPoint)),
          })
        )
      )
    );
  } catch (error) {
    NotebookAnalytics.addToNotebookFailed(
      'uid' in open ? open.uid : '',
      entryPoint,
      'uid' in open ? NOTEBOOK_ADD_TARGET.EXISTING : NOTEBOOK_ADD_TARGET.NEW,
      addPanelFailureReason(error, panelWasBuilt),
      lockTimeRange,
      false
    );
    dispatch(notifyApp(createErrorNotification(addPanelErrorMessage(error))));
  }
}

function addCells(
  open: Params['open'],
  cells: Parameters<typeof addToExistingNotebook>[1],
  entryPoint: NotebookEntryPoint,
  lockTimeRange: boolean
) {
  if ('newTitle' in open) {
    return createNotebookWithContent({ title: open.newTitle }, cells, entryPoint, 'user', lockTimeRange);
  }
  if ('blank' in open) {
    const blank = getBlankSidePanelNotebook();
    if (!blank) {
      throw new Error(t('notebooks.add-panel.blank-closed', 'The notebook closed before the panel was added'));
    }
    return addToUnsavedNotebook(blank.scene, cells);
  }
  return addToExistingNotebook(open.uid, cells, entryPoint, 'user', lockTimeRange);
}
