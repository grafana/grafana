import { type ChatContextItem, type OpenAssistantProps, createAssistantContextItem } from '@grafana/assistant';
import { t } from '@grafana/i18n';

import { type DashboardScene } from '../../scene/DashboardScene';

import { buildDashboardPageSource } from './pageContext';
import { type DashboardPageKind } from './types';

const DASHBOARD_PAGE_ORIGIN = 'grafana/dashboard-create-page';

/**
 * What the Assistant opens with. The dashboard item lets its dashboard tools find the saved dashboard; the structured
 * item is the dashboard as it is on screen, with unsaved edits, the time range and the variable values.
 */
export function dashboardPageContext(dashboard: DashboardScene): ChatContextItem[] {
  const source = buildDashboardPageSource(dashboard);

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
      data: source,
    }),
  ];
}

// The Assistant picks the dashboard-story-page Skill from the prompt. It never auto-sends a request that names a
// Skill, so the prompt names a Page instead.
function dashboardPagePrompt(kind: DashboardPageKind): string {
  switch (kind) {
    case 'presentation':
      return t(
        'dashboard.sidebar.create-page.prompt-presentation',
        'Create a presentation Page from this dashboard: slides with speaker notes for a meeting.'
      );
    case 'exec-summary':
      return t(
        'dashboard.sidebar.create-page.prompt-exec-summary',
        'Create an executive summary Page from this dashboard for leadership.'
      );
  }
}

/** Sent straight away: the user confirms the storyboard the Skill proposes before anything is built. */
export function dashboardPageAssistantProps(dashboard: DashboardScene, kind: DashboardPageKind): OpenAssistantProps {
  return {
    origin: DASHBOARD_PAGE_ORIGIN,
    mode: 'assistant',
    prompt: dashboardPagePrompt(kind),
    context: dashboardPageContext(dashboard),
    autoSend: true,
  };
}
