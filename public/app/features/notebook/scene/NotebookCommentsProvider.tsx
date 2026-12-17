import { type ReactNode } from 'react';

import { useGrafana } from 'app/core/context/GrafanaContext';
import { KioskMode } from 'app/types/dashboard';

import { CommentsProvider } from '../../comments/CommentsExtension';
import { NOTEBOOK_KIND } from '../constants';

import { type NotebookScene } from './NotebookScene';

export function NotebookCommentsProvider({ scene, children }: { scene: NotebookScene; children: ReactNode }) {
  const { uid } = scene.useState();
  const { chrome } = useGrafana();
  const { kioskMode } = chrome.useState();

  if (kioskMode === KioskMode.Full) {
    return <>{children}</>;
  }

  return <CommentsProvider target={{ kind: NOTEBOOK_KIND, name: uid ?? '' }}>{children}</CommentsProvider>;
}
