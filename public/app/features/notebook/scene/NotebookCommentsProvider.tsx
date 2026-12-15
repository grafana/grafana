import { type ReactNode } from 'react';

import { CommentsProvider } from '../../comments/CommentsExtension';
import { NOTEBOOK_KIND } from '../constants';

import { type NotebookScene } from './NotebookScene';

export function NotebookCommentsProvider({ scene, children }: { scene: NotebookScene; children: ReactNode }) {
  const { uid } = scene.useState();
  return <CommentsProvider target={{ kind: NOTEBOOK_KIND, name: uid ?? '' }}>{children}</CommentsProvider>;
}
