import { useEffect } from 'react';

import { useAssistantComposerEntry } from '../composer/useAssistantComposerEntry';

import { takeComposerRequestOverAssistantEdit } from './pendingChangesSave';

/**
 * Asks the Assistant to enter Composer over the edit Grafana opened for it on this dashboard, once: as the mode
 * notebook mode switch does, opening the Assistant sidebar when it is closed so a listener can register. Waits until the sidebar
 * knows the Assistant's component, which a fresh load learns only after the page shows. If the user has left
 * Editing by then, the request is dropped rather than made over Viewing, and so is one a session already open
 * (one Assistant entered by itself) covers.
 */
export function useComposerOverAssistantEdit(uid: string | undefined, isEditing: boolean, sessionOpen = false) {
  const entry = useAssistantComposerEntry('dashboard');
  useEffect(() => {
    if (!uid) {
      return;
    }
    // Leaving Editing ends the Assistant's edit, so the request goes too, even before it can be made: Editing
    // entered later is the user's own session.
    if (!isEditing || sessionOpen) {
      takeComposerRequestOverAssistantEdit(uid);
      return;
    }
    if (entry && takeComposerRequestOverAssistantEdit(uid)) {
      entry.request({ resource: 'dashboard', uid }, { assistantEdit: true });
    }
  }, [entry, uid, isEditing, sessionOpen]);
}

/** Makes the request from the dashboard page. Rendered only with Composer on, so the page is untouched without it. */
export function ComposerOverAssistantEdit({
  uid,
  isEditing,
  sessionOpen,
}: {
  uid: string | undefined;
  isEditing: boolean;
  sessionOpen: boolean;
}) {
  useComposerOverAssistantEdit(uid, isEditing, sessionOpen);
  return null;
}
