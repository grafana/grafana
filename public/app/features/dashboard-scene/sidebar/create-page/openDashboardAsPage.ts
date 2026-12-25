import { type ChatContextItem, type OpenAssistantProps, createAssistantContextItem } from '@grafana/assistant';
import { t } from '@grafana/i18n';

import { type DashboardScene } from '../../scene/DashboardScene';

import { buildDashboardPageSource } from './pageContext';
import { type DashboardPageKind, type DashboardPageRequest, type DashboardPageSource } from './types';

const DASHBOARD_PAGE_ORIGIN = 'grafana/dashboard-create-page';

/**
 * What the Assistant opens with. The dashboard item lets its dashboard tools find the saved dashboard; the structured
 * item is the dashboard as it is on screen, with unsaved edits, the time range and the variable values.
 */
async function dashboardPageContext(dashboard: DashboardScene, kind: DashboardPageKind): Promise<ChatContextItem[]> {
  const source = await buildDashboardPageSource(dashboard);
  const data: DashboardPageSource & { request: DashboardPageRequest } = { ...source, request: { kind } };

  return [
    createAssistantContextItem('dashboard', {
      dashboardUid: source.uid,
      dashboardTitle: source.title,
      folderUid: source.folderUid,
      folderTitle: source.folderTitle,
    }),
    createAssistantContextItem('structured', {
      title: t('dashboard.sidebar.create-page.context-title', 'Dashboard on screen: {{title}}', {
        title: source.title,
      }),
      icon: 'apps',
      data,
    }),
  ];
}

// Not translated: the Assistant picks its Page skill from this wording, and a translation could lose the word "Page"
// that the routing depends on. The skill reads the format from the attached request, not from this text.
function dashboardPagePrompt(kind: DashboardPageKind): string {
  switch (kind) {
    case 'presentation':
      return 'Create a presentation Page from this dashboard: slides with speaker notes for a meeting.';
    case 'exec-summary':
      return 'Create an executive summary Page from this dashboard for leadership.';
  }
}

/** Sent straight away: the user confirms the storyboard the Skill proposes before anything is built. */
export async function dashboardPageAssistantProps(
  dashboard: DashboardScene,
  kind: DashboardPageKind
): Promise<OpenAssistantProps> {
  return {
    origin: DASHBOARD_PAGE_ORIGIN,
    mode: 'assistant',
    prompt: dashboardPagePrompt(kind),
    context: await dashboardPageContext(dashboard, kind),
    autoSend: true,
  };
}
