import { store } from '@grafana/data';
import { getAppEvents } from '@grafana/runtime';
import {
  CORE_NOTEBOOKS_COMPONENT_TITLE,
  CORE_NOTEBOOKS_PLUGIN_ID,
} from 'app/core/components/AppChrome/ExtensionSidebar/coreSidebarComponents';
import { OpenExtensionSidebarEvent } from 'app/types/events';

/** The notebook the sidebar shows next time it opens. */
export const SIDE_PANEL_NOTEBOOK_STORAGE_KEY = 'grafana.notebooks.sidePanel.uid';

/** Cells that just landed in a notebook from Add to notebook. */
export interface NotebookCaptureEvent {
  uid: string;
  /** Index of the first new cell in the notebook's cells. */
  firstPosition: number;
  count: number;
}

type CaptureListener = (event: NotebookCaptureEvent) => void;
type OpenListener = (uid: string) => void;

const captureListeners = new Set<CaptureListener>();
const openListeners = new Set<OpenListener>();

export function emitNotebookCapture(event: NotebookCaptureEvent): void {
  captureListeners.forEach((listener) => listener(event));
}

export function onNotebookCapture(listener: CaptureListener): () => void {
  captureListeners.add(listener);
  return () => {
    captureListeners.delete(listener);
  };
}

/** Opens the sidebar on a notebook, e.g. from the toast after an add. Never an empty one. */
export function openNotebookInSidePanel(uid: string): void {
  store.set(SIDE_PANEL_NOTEBOOK_STORAGE_KEY, uid);
  // A sidebar that is already open switches; a closed one reads the key above as it mounts.
  openListeners.forEach((listener) => listener(uid));
  getAppEvents().publish(
    new OpenExtensionSidebarEvent({
      pluginId: CORE_NOTEBOOKS_PLUGIN_ID,
      componentTitle: CORE_NOTEBOOKS_COMPONENT_TITLE,
    })
  );
}

export function onOpenNotebookInSidePanel(listener: OpenListener): () => void {
  openListeners.add(listener);
  return () => {
    openListeners.delete(listener);
  };
}
