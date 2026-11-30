/**
 * UPDATE_PLAN command
 *
 * Replaces the plan an editable preview owns with a revised one, and re-renders the preview from it.
 * Chat revisions and Composer comments go through here while a preview is open, so they build on the
 * plan as the user has arranged it instead of re-proposing from scratch.
 */
import * as z from 'zod/mini';

import { appEvents } from 'app/core/app_events';

import type { DashboardScene } from '../../scene/DashboardScene';
import { type DashboardPlan } from '../../scene/dashboardPlan';
import { TabsLayoutManager } from '../../scene/layout-tabs/TabsLayoutManager';
import { DashboardPlanChangedEvent } from '../../scene/planningEvents';

import { renderPlanCommand } from './renderPlan';
import { parseRenderPlanPayload, payloads } from './schemas';
import { requiresEdit, type MutationCommand } from './types';

export type UpdatePlanPayload = z.infer<typeof payloads.updatePlan>;

export type PlanUpdateOutcome =
  | { status: 'applied'; plan: DashboardPlan; revision: number }
  | { status: 'closed' | 'stale' | 'invalid'; message: string };

/* eslint-disable @grafana/i18n/no-untranslated-strings -- outcome messages are read by the Assistant model */
export async function updatePlan(
  scene: DashboardScene,
  planId: string,
  plan: unknown,
  baseRevision: number
): Promise<PlanUpdateOutcome> {
  const { planning } = scene.state;
  if (!scene.isActive || planning?.phase !== 'preview' || planning.planId !== planId || !planning.editable) {
    return { status: 'closed', message: 'No editable preview of this plan is open.' };
  }
  if (baseRevision !== planning.editable.revision) {
    return {
      status: 'stale',
      message: `The plan changed since it was read (revision ${baseRevision}, now ${planning.editable.revision}). Read it again.`,
    };
  }
  const parsed = parseRenderPlanPayload(
    { ...(typeof plan === 'object' && plan !== null ? plan : {}), planId, phase: 'preview' },
    { editing: true }
  );
  if (!parsed.success) {
    const issues = parsed.error.issues.map((issue) => `${issue.path.join('.') || 'plan'}: ${issue.message}`);
    return { status: 'invalid', message: `Validation failed: ${issues.join(', ')}` };
  }

  // Re-rendering replaces the body, which would show the first tab again.
  const currentTabSlug =
    scene.state.body instanceof TabsLayoutManager ? scene.state.body.state.currentTabSlug : undefined;

  const result = await renderPlanCommand.handler(parsed.data, { scene });
  const rendered = scene.state.planning;
  if (!result.success || rendered?.phase !== 'preview' || !rendered.editable) {
    return { status: 'invalid', message: result.error ?? 'The plan could not be rendered.' };
  }

  const body = scene.state.body;
  if (
    currentTabSlug &&
    body instanceof TabsLayoutManager &&
    body.state.tabs.some((tab) => tab.getSlug() === currentTabSlug)
  ) {
    body.setState({ currentTabSlug });
  }

  // RENDER_PLAN starts a fresh preview at revision 0; this is the same preview, one change on.
  const revision = baseRevision + 1;
  scene.setState({ planning: { ...rendered, editable: { plan: rendered.editable.plan, revision } } });
  appEvents.publish(new DashboardPlanChangedEvent({ planId, revision }));
  return { status: 'applied', plan: rendered.editable.plan, revision };
}
/* eslint-enable @grafana/i18n/no-untranslated-strings */

export const updatePlanCommand: MutationCommand<UpdatePlanPayload> = {
  name: 'UPDATE_PLAN',
  description: z.globalRegistry.get(payloads.updatePlan)?.description ?? '',
  payloadSchema: payloads.updatePlan,
  permission: requiresEdit,
  readOnly: false,

  handler: async ({ planId, baseRevision, plan }, { scene }) => {
    const outcome = await updatePlan(scene, planId, plan, baseRevision);
    if (outcome.status !== 'applied') {
      return { success: false, error: outcome.message, changes: [] };
    }
    return {
      success: true,
      data: { plan: outcome.plan, revision: outcome.revision },
      changes: [{ path: '/', previousValue: null, newValue: outcome.plan.title }],
    };
  },
};
