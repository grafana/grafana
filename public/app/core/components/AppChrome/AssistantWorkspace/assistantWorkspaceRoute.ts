import { ASSISTANT_APP_ID } from 'app/core/appPluginIds';
const ASSISTANT_WORKSPACE_URL = `/a/${ASSISTANT_APP_ID}/workspace`;

const CREATE_PAGE_URL = `/a/${ASSISTANT_APP_ID}/pages/new`;

// Per browser tab, so Exit Workspace returns where this tab came from.
const PAGE_BEFORE_WORKSPACE_KEY = 'grafana.assistant.workspace.pageBefore';

interface WorkspaceLocation {
  pathname: string;
  search: string;
  hash: string;
}

interface PageBeforeWorkspace {
  url: string;
  // The assistant sidebar that was open there, reopened when the user leaves the workspace.
  sidebarComponentId?: string;
}

function isPathUnder(pathname: string, base: string): boolean {
  return pathname === base || pathname.startsWith(`${base}/`);
}

/**
 * Whether the path shows the Assistant Workspace. `/pages/new`, which also holds unsaved pages, shows the Workspace
 * opened on the page builder only while the Assistant's pages standalone view is off. With that view on, it is a
 * regular plugin page beside the Assistant sidebar, so it gets the regular top bar.
 */
export function isAssistantWorkspacePath(pathname: string, pagesStandaloneView: boolean): boolean {
  return (
    isPathUnder(pathname, ASSISTANT_WORKSPACE_URL) || (!pagesStandaloneView && isPathUnder(pathname, CREATE_PAGE_URL))
  );
}

export function workspaceUrlFor(chatId: string | undefined): string {
  return chatId ? `${ASSISTANT_WORKSPACE_URL}/${encodeURIComponent(chatId)}` : ASSISTANT_WORKSPACE_URL;
}

export function rememberPageBeforeWorkspace(location: WorkspaceLocation, sidebarComponentId: string | undefined) {
  const page: PageBeforeWorkspace = {
    url: location.pathname + location.search + location.hash,
    sidebarComponentId,
  };
  try {
    window.sessionStorage.setItem(PAGE_BEFORE_WORKSPACE_KEY, JSON.stringify(page));
  } catch {
    // Storage can be full or blocked; Exit Workspace then falls back to Home.
  }
}

export function getPageBeforeWorkspace(): PageBeforeWorkspace | undefined {
  try {
    const stored: unknown = JSON.parse(window.sessionStorage.getItem(PAGE_BEFORE_WORKSPACE_KEY) ?? 'null');
    if (typeof stored !== 'object' || stored === null || !('url' in stored) || typeof stored.url !== 'string') {
      return undefined;
    }
    const sidebarComponentId =
      'sidebarComponentId' in stored && typeof stored.sidebarComponentId === 'string'
        ? stored.sidebarComponentId
        : undefined;
    return { url: stored.url, sidebarComponentId };
  } catch {
    return undefined;
  }
}
