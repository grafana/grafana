import { useCallback, useRef, useState } from 'react';

import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { useAppNotification } from 'app/core/copy/appNotification';

import { NotebookAnalytics } from '../analytics/main';
import { type NotebookDuplicateSource } from '../analytics/types';
import { duplicateNotebook } from '../api/notebookResource';
import { notebookEditUrl } from '../urls';

export function useDuplicateNotebook(source: NotebookDuplicateSource) {
  const [isDuplicating, setIsDuplicating] = useState(false);
  const inFlight = useRef(false);
  const notifyApp = useAppNotification();

  const duplicate = useCallback(
    async (uid: string, beforeDuplicate?: () => Promise<void>) => {
      if (inFlight.current) {
        return;
      }
      inFlight.current = true;
      setIsDuplicating(true);
      try {
        await beforeDuplicate?.();
        const created = await duplicateNotebook(uid);
        NotebookAnalytics.createdFromDuplicate(created.uid, source, created.cellCount);
        locationService.push(notebookEditUrl(created.uid));
        notifyApp.success(t('notebooks.duplicate.success', 'Notebook duplicated'));
      } catch (error) {
        notifyApp.error(
          t('notebooks.duplicate.error', 'Failed to duplicate notebook'),
          error instanceof Error ? error.message : undefined
        );
      } finally {
        inFlight.current = false;
        setIsDuplicating(false);
      }
    },
    [notifyApp, source]
  );

  return { duplicate, isDuplicating };
}
