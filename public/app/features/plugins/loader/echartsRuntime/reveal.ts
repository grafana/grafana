import type { LabelText } from './geometry';

/** Show the hidden edge values that belong to `focus`, the hovered or pinned mark of the chart. */
export function revealEdgeLabelsFor(zr: object & Chart, focus: FocusedMark | null): void {
  const state = zr[chartState];
  if (state == null) {
    return;
  }
  state.shownFor = focusKey(focus);
  applyReveal(state);
}

/**
 * Show the hidden edge values of the mark of a hovered legend row. These replace the values of the chart focus until
 * the legend hover ends with `null`. Then the values of a pinned mark come back without a new cursor event.
 */
export function revealEdgeLabelsForLegend(zr: object & Chart, focus: FocusedMark | null): void {
  const state = zr[chartState];
  if (state == null) {
    return;
  }
  state.legendFor = focusKey(focus);
  applyReveal(state);
}

const focusKey = (focus: FocusedMark | null): string | null =>
  (focus?.dataType === 'node' || focus?.dataType === 'edge') && focus.seriesIndex != null && focus.dataIndex != null
    ? markKey(focus.seriesIndex, focus.dataType, focus.dataIndex)
    : null;

/** Set a label's visibility, repainting only when it is actually changing. */
function show(label: LabelText, visible: boolean): void {
  const ignore = !visible;
  if (label.ignore !== ignore) {
    label.ignore = ignore;
    label.markRedraw();
  }
}

/** A chart item that can reveal labels. */
export interface FocusedMark {
  seriesIndex?: number;
  dataIndex?: number;
  dataType?: string;
}

/** Hidden edge labels keyed by the marks that reveal them. */
export type RevealIndex = Map<string, LabelText[]>;

interface ChartState {
  revealed: RevealIndex;
  /** The labels on screen because their mark is focused, so they can be put back. */
  shown: LabelText[];
  /** The hovered or pinned mark of the chart. */
  shownFor: string | null;
  /** The mark of the hovered legend row. It wins over `shownFor` while it is set. */
  legendFor: string | null;
}

/** Per chart, keyed by its ZRender instance. */
const chartState = /*#__PURE__*/ Symbol.for('@grafana/echarts-initializer/edge-labels/v1');
type Chart = { [chartState]?: ChartState };

export const markKey = (seriesIndex: number, dataType: 'node' | 'edge', dataIndex: number) =>
  `${seriesIndex}:${dataType}:${dataIndex}`;

/**
 * Replace hidden labels and preserve the current focus.
 * Each render resets `ignore` through `setLabelStyle`.
 * Without this step, a data refresh hides a pinned value because the pinned node sends no new cursor event.
 */
export function setRevealIndex(zr: object & Chart, revealed: RevealIndex): void {
  const previous = zr[chartState];
  const state: ChartState = {
    revealed,
    shown: [],
    shownFor: previous?.shownFor ?? null,
    legendFor: previous?.legendFor ?? null,
  };
  zr[chartState] = state;
  applyReveal(state);
}

/** Bring the labels of the focused mark on screen and take the previous ones off. */
function applyReveal(state: ChartState): void {
  const key = state.legendFor ?? state.shownFor;
  const next = key == null ? [] : (state.revealed.get(key) ?? []);
  for (const label of state.shown) {
    if (!next.includes(label)) {
      show(label, false);
    }
  }
  state.shown = next;
  for (const label of next) {
    show(label, true);
  }
}
