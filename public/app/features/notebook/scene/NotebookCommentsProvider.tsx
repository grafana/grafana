import { type ReactNode } from 'react';

import { CommentsProvider } from '../../comments/CommentsExtension';
import { NOTEBOOK_KIND } from '../constants';

import { type NotebookScene } from './NotebookScene';

/**
 * The comments of a notebook, for everything a surface shows of it: the document (whose cells hold the comment
 * buttons and, after it, the boxes; see `CommentsLayer`) and, where there is one, the sidebar with its panel.
 * One that has not been saved has no uid to comment on yet; the provider stays mounted regardless, so the
 * first save does not remount the document.
 */
export function NotebookCommentsProvider({ scene, children }: { scene: NotebookScene; children: ReactNode }) {
  const { uid } = scene.useState();
  return <CommentsProvider target={{ kind: NOTEBOOK_KIND, name: uid ?? '' }}>{children}</CommentsProvider>;
}
