import { t } from '@grafana/i18n';

import { updatePlan } from '../mutation-api/commands/updatePlan';
import type { DashboardScene } from '../scene/DashboardScene';
import { dashboardPlanEditingEnabled } from '../scene/dashboardModes';
import { type DashboardPlan } from '../scene/dashboardPlan';

import { type ComposerDocument, type ComposerDocumentEvents } from './ComposerDocument';
import type { ComposerSession } from './ComposerSession';
import { DashboardComposerDocument } from './DashboardComposerDocument';
import { type Box } from './composerGeometry';
import {
  type ApplyOutcome,
  type ComposerApplyOptions,
  type ComposerExitResult,
  type ComposerTarget,
  type ElementPick,
  type ElementPoint,
  type ElementRef,
  type RegionPick,
} from './types';

/**
 * A dashboard plan preview as a Composer document: its spec is the plan the preview owns, and a
 * comment revises the plan instead of the dashboard. The preview's placeholders are real panels keyed
 * by their plan ids, so picking, regions and pins work as on a dashboard; only reads and writes differ.
 * A write re-renders the preview from the revised plan and never enters edit mode.
 */
export class PlanComposerDocument implements ComposerDocument<DashboardPlan, ComposerSession<DashboardPlan>> {
  public readonly target: ComposerTarget;
  public readonly elementSelector: string;
  public readonly elementKeyAttribute: string;
  public readonly reportsSave = false;

  private readonly elements: DashboardComposerDocument;
  private session?: ComposerSession<DashboardPlan>;

  public constructor(private readonly scene: DashboardScene) {
    this.elements = new DashboardComposerDocument(scene);
    this.elementSelector = this.elements.elementSelector;
    this.elementKeyAttribute = this.elements.elementKeyAttribute;
    this.target = { resource: 'plan', uid: scene.state.planning?.planId ?? '' };
  }

  public elementHint(): string {
    return t(
      'dashboard.composer.overlay.hint-plan-panel',
      'Click to comment on a planned panel, or drag to draw a region'
    );
  }

  public attach(session: ComposerSession<DashboardPlan>): boolean {
    this.session = session;
    return this.scene.enterComposerMode(session);
  }

  public start(events: ComposerDocumentEvents): () => void {
    // The pins re-measure when the plan is arranged or revised, both of which replace layout state.
    const subscription = this.scene.subscribeToState((next, previous) => {
      if (next.planning !== previous.planning || next.body !== previous.body) {
        events.layoutChanged();
      }
      // Build and Dismiss end the preview, and with it the document.
      if (next.planning?.planId !== this.target.uid || next.planning?.phase !== 'preview') {
        this.session?.exit();
      }
    });
    return () => subscription.unsubscribe();
  }

  public isEnabled(): boolean {
    return dashboardPlanEditingEnabled();
  }

  public detach(): void {
    this.scene.exitComposerMode();
  }

  public canWrite(): boolean {
    return this.isOpenPreview();
  }

  public onCanWriteChange(listener: (canWrite: boolean) => void): () => void {
    let last = this.canWrite();
    const subscription = this.scene.subscribeToState(() => {
      const now = this.canWrite();
      if (now !== last) {
        last = now;
        listener(now);
      }
    });
    return () => subscription.unsubscribe();
  }

  public async finish(): Promise<ComposerExitResult> {
    return {};
  }

  public readSpec(): { spec: DashboardPlan; revision: number } {
    const { planning } = this.scene.state;
    const editable = planning?.phase === 'preview' ? planning.editable : undefined;
    if (!editable) {
      throw new Error('No editable plan preview is open.');
    }
    return { spec: editable.plan, revision: editable.revision };
  }

  public async applySpec(
    spec: DashboardPlan,
    { signal, baseRevision }: ComposerApplyOptions,
    isOpen: () => boolean
  ): Promise<ApplyOutcome<DashboardPlan>> {
    /* eslint-disable @grafana/i18n/no-untranslated-strings -- outcome messages are read by the Assistant model */
    if (!isOpen() || !this.isOpenPreview() || this.scene.getComposerSession() !== this.session) {
      return { status: 'closed', message: 'The Composer session has ended. Nothing was changed.' };
    }
    if (signal.aborted) {
      return { status: 'aborted', message: 'The request was stopped before the plan was changed.' };
    }
    /* eslint-enable @grafana/i18n/no-untranslated-strings */
    // The plan's id comes from the preview, never from the written spec.
    const outcome = await updatePlan(this.scene, this.target.uid, spec, baseRevision);
    return outcome.status === 'applied'
      ? { status: 'applied', appliedSpec: outcome.plan, revision: outcome.revision }
      : outcome;
  }

  private isOpenPreview(): boolean {
    const { planning } = this.scene.state;
    return planning?.phase === 'preview' && planning.planId === this.target.uid && Boolean(planning.editable);
  }

  public resolveElementPick(key: string, point: ElementPoint): ElementPick | null {
    return this.elements.resolveElementPick(key, point);
  }

  public resolveVariablePick(key: string): ElementPick | null {
    return this.elements.resolveVariablePick(key);
  }

  public findElementRoot(ref: ElementRef): HTMLElement | null {
    return this.elements.findElementRoot(ref);
  }

  public isHidden(ref: ElementRef): boolean {
    return this.elements.isHidden(ref);
  }

  public regionContext(): { tabKeys: string[]; tabPath: string[]; timeRange: RegionPick['timeRange'] } {
    return this.elements.regionContext();
  }

  public isRegionShown(tabKeys: string[]): boolean {
    return this.elements.isRegionShown(tabKeys);
  }

  public findIntersectingElements(rect: Box, container: HTMLElement | null): Array<{ ref: ElementRef; label: string }> {
    return this.elements.findIntersectingElements(rect, container);
  }

  public findCaptureRoot(rect: Box, container: HTMLElement): HTMLElement {
    return this.elements.findCaptureRoot(rect, container);
  }
}
