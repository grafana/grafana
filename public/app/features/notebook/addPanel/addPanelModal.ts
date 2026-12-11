import { t } from '@grafana/i18n';

import { canCreateNotebooks, canEditNotebooks } from '../permissions';

/**
 * Deliberately free of any heavy imports. Both entry points load with the app and need these two
 * values before the picker itself is loaded, so anything imported here lands in the main bundle.
 */

/** Shared so the dashboard's own Modal and Explore's plugin-extension modal carry the same title. */
export function addPanelToNotebookTitle(): string {
  return t('notebooks.add-panel.title', 'Add panel to notebook');
}

export function addPanelToNotebookMenuLabel(): string {
  if (!canCreateNotebooks()) {
    return t('notebooks.add-panel.menu-add-to-existing', 'Add to existing notebook…');
  }
  if (!canEditNotebooks()) {
    return t('notebooks.add-panel.menu-add-to-new', 'Add to new notebook…');
  }
  return t('notebooks.add-panel.menu-add-to-new-or-existing', 'Add to new or existing notebook…');
}

export function addPanelToLastNotebookMenuLabel(title: string): string {
  return t('notebooks.add-panel.menu-add-to-last', 'Add to last notebook: {{title}}', { title });
}

/**
 * Wider than the 750px default so a notebook title, its meta line and its tags fit on one row
 * without the card wrapping. Shared with Explore, whose modal chrome takes a width rather than a
 * class.
 */
export const ADD_PANEL_MODAL_WIDTH = 900;
