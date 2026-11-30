import { css } from '@emotion/css';
import { useEffect, useSyncExternalStore } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t, Trans } from '@grafana/i18n';
import { Badge, Button, Icon, ToolbarButton, ToolbarButtonRow, Tooltip, useStyles2 } from '@grafana/ui';

import { canEnterPlanComposer } from '../../composer/composerAccess';
import { getPendingComposerEnterTarget, subscribeToComposerEnterRequests } from '../../composer/composerEntryRequests';
import { useAssistantComposerEntry } from '../../composer/useAssistantComposerEntry';
import { type DashboardScene } from '../DashboardScene';
import { isComposerMode } from '../dashboardModes';
import { type DashboardPlanPreviewState } from '../types/dashboard';

/**
 * Plan actions replace normal dashboard actions until the user builds or dismisses
 * the proposal.
 */
export function PlanningBanner({
  dashboard,
  planning,
}: {
  dashboard: DashboardScene;
  planning: DashboardPlanPreviewState;
}) {
  const { planTitle, onBuild, onDismiss } = planning;
  const styles = useStyles2(getStyles);

  return (
    <div className={styles.banner}>
      <div className={styles.summary}>
        <Icon name="ai-sparkle" />
        <Badge
          className={styles.planLabel}
          color="blue"
          text={<Trans i18nKey="dashboard.planning-banner.preview-label">Preview</Trans>}
        />
        <span className={styles.planTitle}>{planTitle}</span>
      </div>
      <ToolbarButtonRow alignment="right">
        <PlanComposerButton dashboard={dashboard} planId={planning.planId} />
        <Button
          variant="secondary"
          size="sm"
          onClick={onDismiss}
          data-testid={selectors.components.NavToolbar.editDashboard.planningDismissButton}
        >
          <Trans i18nKey="dashboard.planning-banner.dismiss">Dismiss</Trans>
        </Button>
        <Button
          variant="primary"
          size="sm"
          onClick={onBuild}
          data-testid={selectors.components.NavToolbar.editDashboard.planningBuildButton}
        >
          <Trans i18nKey="dashboard.planning-banner.build">Build</Trans>
        </Button>
      </ToolbarButtonRow>
    </div>
  );
}

/** Plans Composer opened on by itself, so closing it is not undone by opening it again. */
const openedPlans = new Set<string>();

/**
 * Composer on the plan: the preview is arranged there, and comments on the placeholders revise the plan.
 * Offered once the preview owns the plan (plan editing on) and Assistant listens for plan entry requests.
 * It opens by itself once per plan, with no tool on, since the preview can be arranged only there; the
 * preview is Assistant's own work, so the entry is for Assistant's edit.
 */
function PlanComposerButton({ dashboard, planId }: { dashboard: DashboardScene; planId: string }) {
  const entry = useAssistantComposerEntry('plan');
  const pending = useSyncExternalStore(subscribeToComposerEnterRequests, getPendingComposerEnterTarget);
  const state = dashboard.useState();
  const inComposer = isComposerMode(state);
  const canEnter = !inComposer && canEnterPlanComposer(dashboard, planId).ok;
  const opening = pending?.resource === 'plan' && pending.uid === planId;
  useEffect(() => {
    if (entry && canEnter && !opening && !openedPlans.has(planId)) {
      openedPlans.add(planId);
      entry.request({ resource: 'plan', uid: planId }, { assistantEdit: true });
    }
  }, [entry, canEnter, opening, planId]);
  if (!entry || (!inComposer && !canEnter)) {
    return null;
  }
  return (
    <Tooltip
      placement="bottom"
      content={
        opening
          ? t('dashboard.planning-banner.composer-opening', 'Opening Composer…')
          : t(
              'dashboard.planning-banner.composer-description',
              'Arrange the planned panels, or point at one and ask the Assistant to change it.'
            )
      }
    >
      <ToolbarButton
        variant={inComposer ? 'active' : 'canvas'}
        icon={opening ? 'spinner' : 'ai-select'}
        aria-label={t('dashboard.planning-banner.composer', 'Composer')}
        aria-pressed={inComposer}
        aria-busy={opening}
        onClick={() =>
          inComposer ? dashboard.leaveComposer() : !opening && entry.request({ resource: 'plan', uid: planId })
        }
      />
    </Tooltip>
  );
}

function getStyles(theme: GrafanaTheme2) {
  return {
    banner: css({
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      gap: theme.spacing(2),
      margin: theme.spacing(1, 0),
      padding: theme.spacing(1.5, 2),
      border: `2px solid ${theme.colors.info.subtleBorder}`,
      borderRadius: theme.shape.radius.default,
      backgroundColor: theme.colors.info.subtleBackground,
      color: theme.colors.text.primary,
    }),
    summary: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      minWidth: 0,
    }),
    /**
     * Keep the mode label separate so it stays visible when a long title truncates.
     */
    planLabel: css({
      flexShrink: 0,
    }),
    planTitle: css({
      fontWeight: theme.typography.fontWeightMedium,
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
    }),
  };
}

export function resetOpenedPlansForTests() {
  openedPlans.clear();
}
