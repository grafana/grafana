import { t, Trans } from '@grafana/i18n';
import { TextLink } from '@grafana/ui';
import { createErrorNotification, createSuccessNotification } from 'app/core/copy/appNotification';
import { notifyApp } from 'app/core/reducers/appNotification';
import { dispatch } from 'app/store/store';

import { NotebookAnalytics } from '../analytics/main';
import { NOTEBOOK_ADD_TARGET, NOTEBOOK_ADD_VIA, type NotebookEntryPoint } from '../analytics/types';
import { NotebookUnavailableError } from '../api/notebookResource';
import { type PanelElement } from '../types';
import { loadSourceForEntryPoint, notebookEditHref } from '../urls';

import { addPanelErrorMessage, addPanelFailureReason, addToExistingNotebook } from './addPanelToNotebook';
import { clearRecentNotebook, getRecentNotebook, type RecentNotebook, setRecentNotebook } from './recentNotebook';

const inFlightAdds = new Set<string>();
const pendingWrites = new Map<string, { settled: Promise<void>; unavailable: boolean }>();

function enqueueNotebookWrite<T>(uid: string, write: () => Promise<T>): Promise<T | undefined> {
  const queue = pendingWrites.get(uid) ?? { settled: Promise.resolve(), unavailable: false };
  const result = queue.settled.then(async () => {
    if (queue.unavailable) {
      return undefined;
    }

    try {
      return await write();
    } catch (error) {
      if (error instanceof NotebookUnavailableError) {
        queue.unavailable = true;
      }
      throw error;
    }
  });
  const settled = result.then(
    () => {},
    () => {}
  );
  queue.settled = settled;
  pendingWrites.set(uid, queue);
  void settled.then(() => {
    if (pendingWrites.get(uid)?.settled === settled) {
      pendingWrites.delete(uid);
    }
  });
  return result;
}

export async function quickAddPanelToNotebook(
  buildPanel: () => Promise<PanelElement>,
  entryPoint: NotebookEntryPoint,
  isLibraryPanel: boolean,
  openPicker: () => void,
  sourceKey: string,
  destination: RecentNotebook | undefined
): Promise<void> {
  const inFlightKey = `${entryPoint}:${sourceKey}`;
  if (inFlightAdds.has(inFlightKey)) {
    return;
  }

  const matchesDestination = () => {
    const current = getRecentNotebook();
    return current && destination && current.uid === destination.uid && current.title === destination.title;
  };
  if (!destination || !matchesDestination()) {
    openPicker();
    return;
  }

  inFlightAdds.add(inFlightKey);
  let panelWasBuilt = false;
  let lockTimeRange = false;

  try {
    const panel = await buildPanel();
    panelWasBuilt = true;
    lockTimeRange =
      panel.kind === 'Panel' &&
      Boolean(panel.spec.data.spec.queryOptions.timeFrom && panel.spec.data.spec.queryOptions.timeTo);
    const added = await enqueueNotebookWrite(destination.uid, () =>
      addToExistingNotebook(
        destination.uid,
        [{ kind: 'panel', panel, isLibraryPanel }],
        entryPoint,
        'user',
        lockTimeRange,
        false,
        undefined,
        NOTEBOOK_ADD_VIA.RECENT_NOTEBOOK
      )
    );
    if (!added) {
      return;
    }
    if (matchesDestination()) {
      setRecentNotebook(added.uid, added.title);
    }
    dispatch(
      notifyApp(
        createSuccessNotification(
          t('notebooks.add-panel.success', 'Panel added to {{title}}', {
            title: added.title,
            interpolation: { escapeValue: false },
          }),
          '',
          undefined,
          <TextLink href={notebookEditHref(added.uid, loadSourceForEntryPoint(entryPoint))}>
            <Trans i18nKey="notebooks.add-panel.success-open-link">Open notebook</Trans>
          </TextLink>
        )
      )
    );
  } catch (error) {
    NotebookAnalytics.addToNotebookFailed(
      destination.uid,
      entryPoint,
      NOTEBOOK_ADD_TARGET.EXISTING,
      addPanelFailureReason(error, panelWasBuilt),
      lockTimeRange,
      false
    );

    if (error instanceof NotebookUnavailableError) {
      if (matchesDestination()) {
        clearRecentNotebook();
      }
      openPicker();
    } else {
      dispatch(notifyApp(createErrorNotification(addPanelErrorMessage(error))));
    }
  } finally {
    inFlightAdds.delete(inFlightKey);
  }
}
