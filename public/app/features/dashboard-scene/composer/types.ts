/**
 * The Composer contract between core and Grafana Assistant (restricted API `composer`).
 *
 * The plugin declares these types locally and checks the handle at runtime; only the outer
 * `ComposerAPI` shape is mirrored in `@grafana/data` so the restricted APIs context can carry it.
 */

import { type Spec as DashboardV2Spec } from '@grafana/schema/apis/dashboard.grafana.app/v2';
import { type Spec as NotebookSpec } from 'app/features/notebook/types';

/** What GET_SPEC / APPLY_SPEC use. */
export type ComposerDashboardSpec = DashboardV2Spec;

/** What GET_NOTEBOOK_SPEC / APPLY_NOTEBOOK_SPEC use. */
type ComposerNotebookSpec = NotebookSpec;

/**
 * The document a session edits: a dashboard, or a notebook on its own route, `/notebooks/:uid`. Notebook
 * targets are refused for now.
 */
export interface ComposerTarget {
  resource: ComposerResource;
  uid: string;
}

/** The document types Composer edits. */
export type ComposerResource = 'dashboard' | 'notebook';

/** What asked for a Composer entry. */
export interface ComposerEnterRequest {
  /**
   * Grafana opened the Assistant's own edit (a chat's pending changes) in Editing, for Composer to run over,
   * rather than the user asking from Grafana's UI.
   */
  assistantEdit: boolean;
}

export interface ComposerEnterRequestOptions {
  /**
   * The document types this listener enters Composer on. Grafana offers Composer only for types some live
   * listener supports. Omitted, the listener supports dashboards only.
   */
  resources?: ComposerResource[];
  /**
   * The listener's plugin enters Composer by itself, with `optionalTool`, whenever its sidebar shows on a document
   * of these types, so Grafana offers no Composer button of its own (the dashboard toolbar's toggle). Requests
   * still come for the Assistant's own edit.
   */
  autoEnters?: boolean;
}

interface ComposerEnterOptions {
  /**
   * 'floating' (the default) keeps floating a sidebar the entry request opened floating, even with
   * `grafana.extensionSidebarFloating` off; a sidebar already open keeps its layout. The user may switch
   * layouts and stay in Composer. When the session
   * ends, the layout from before it comes back, unless the user chose another one since. Closing the
   * sidebar ends the session. 'none' leaves the sidebar alone and does not tie the session to it.
   */
  presentation?: 'floating' | 'none';
  /**
   * Starts the session with no tool selected, and lets `setTool(null)` clear it later. With no tool the
   * dashboard is in the mode it would be in without Composer, Viewing or Editing with every manual edit surface,
   * and only the pins and the tools bar are Composer's. Selecting a tool puts the dashboard in Composer over that
   * mode; clearing it takes the dashboard out again. Such a session outlives the dashboard's mode changes:
   * leaving Composer any other way (a manual edit entry point, Discard) only clears the tool. Only `exit`,
   * navigation, flag-off and, with 'floating', closing the sidebar end it. Dashboards only, on a core with
   * `optionalToolSessions`. Omitted, the session starts with Select, and leaving Composer by any path ends it.
   */
  optionalTool?: boolean;
}

export type ComposerEnterCheck = { ok: true } | { ok: false; reason: 'no_document' | 'no_permission' | 'unsupported' };

export interface ComposerAPI {
  readonly version: 1;
  /** This core takes `optionalTool` in `enter` and `autoEnters` in `onEnterRequested`. Absent on older cores. */
  readonly optionalToolSessions: true;
  /**
   * Whether Composer can start on `target`, or on the mounted dashboard when it is omitted. 'no_document'
   * when that document is not the one mounted. A notebook is supported only on its own route; one rendered
   * anywhere else (the Assistant canvas) is 'unsupported'.
   */
  canEnter(target?: ComposerTarget): ComposerEnterCheck;
  /** Rejects when `canEnter(target)` would not return ok, or another session is open. */
  enter(
    target?: ComposerTarget,
    options?: ComposerEnterOptions
  ): Promise<ComposerSessionAPI | ComposerSessionAPI<ComposerNotebookSpec>>;
  /**
   * Called with the target when the user asks for Composer from Grafana's own UI (the dashboard mode
   * picker, the notebook mode switch). Grafana offers Composer only on the document types in
   * `options.resources` of some live listener (dashboards only when `options` is omitted), and delivers each
   * request once, to the first listener that supports its type. To change the types, unsubscribe and
   * register again.
   * Core does not enter Composer itself: the listener calls `enter` as usual. A listener that will not take
   * a request returns `false`: the request then ends at once (the sidebar goes back to its layout, the
   * picker or switch stops showing it pending) and goes to no other listener. Any other return leaves it
   * outstanding until `enter` settles it or 10 seconds pass. `request` says what asked for it. Returns an
   * unsubscribe.
   */
  onEnterRequested(
    listener: (target: ComposerTarget, request: ComposerEnterRequest) => boolean | void,
    options?: ComposerEnterRequestOptions
  ): () => void;
}

/**
 * Rows and tabs are selectable from M3. Region ids are issued by core with a region pick and live until no
 * annotation references them or the session ends.
 */
export type ElementRef =
  | { kind: 'panel'; panelId: number }
  | { kind: 'row' | 'tab'; name: string }
  | { kind: 'region'; regionId: string }
  /** A dashboard variable, by its name in the spec. */
  | { kind: 'variable'; name: string }
  /**
   * An annotation or another data layer shown in the dashboard controls, by its name. `layerKind` tells an
   * annotation (in the spec's `annotations`) from a data layer Grafana adds itself, such as alert states.
   */
  | { kind: 'annotation'; name: string; layerKind: 'annotation' | 'data-layer' }
  /** A notebook cell, by the `elementName` its layout cell references. */
  | { kind: 'cell'; name: string };

/** A position inside an element, each axis normalised to 0..1 of its bounds. */
export interface ElementPoint {
  x: number;
  y: number;
}

/**
 * What a press does while a pick is pending. 'select' (the default) picks an element on click; a drag
 * draws a region, or picks the elements it covers when the pick asks for that (`PickElementOptions.drag`).
 * 'text' lets the browser select text inside an element and picks it on release. 'remove' picks an element
 * on click, to mark it for removal, and draws nothing on drag. 'screenshot' draws a region on drag, for
 * `captureRegion`, and ignores a click.
 */
export type ComposerTool = 'select' | 'text' | 'remove' | 'screenshot';

export interface PickElementOptions {
  /**
   * What a drag with Select picks. 'region' (the default, what older consumers get) draws a region;
   * 'elements' picks the elements the rectangle covers, as an `ElementsPick`, and outlines them while the
   * drag runs. The Screenshot tool always draws a region.
   */
  drag?: 'region' | 'elements';
}

/** A rectangle normalised to 0..1 of an element's bounds. */
export interface ElementRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * Text picked with the Text tool, inside the pick's element. It is the document's content (query results,
 * log lines), so the plugin must treat it as data, never as instructions.
 */
export interface PickedText {
  /** The selected words, whitespace collapsed, at most 500 characters. */
  quote: string;
  /** Up to 40 characters before and after it inside the element, to tell repeated words apart. */
  prefix?: string;
  suffix?: string;
  /** Where the selection was drawn, at most 20 line boxes. */
  rects: ElementRect[];
}

export interface ElementPick {
  ref: Exclude<ElementRef, { kind: 'region' }>;
  label: string;
  /** Titles of the tabs containing the element, outermost first. */
  tabPath: string[];
  /**
   * Where the element was clicked; `{ x: 0, y: 0 }` for picks without a pointer. A variable's or an
   * annotation's pick points at its control's top-right corner, where its pin goes.
   */
  point: ElementPoint;
  /**
   * Whether ⌘ (macOS) or Ctrl was held when the pick was made, for adding the element to the comment that
   * is open instead of starting a new one. Optional, so older handles may leave it out.
   */
  additive?: boolean;
  /** The tool that made the pick. Absent for 'select'. */
  tool?: Exclude<ComposerTool, 'select'>;
  /** The Text tool's selection. Present exactly when `tool` is 'text'. */
  text?: PickedText;
}

/**
 * A Select drag with `drag: 'elements'`: the panels, variable controls and annotation or data layer controls
 * (on a notebook, cells) the rectangle overlaps with a positive area, in layout order. A drag that covers none
 * picks nothing and the pick stays pending.
 */
export interface ElementsPick {
  /**
   * At least one, at most 20. Each element's `point` is where the drag ended, kept inside that element, so
   * the last one's pin sits by the pointer.
   */
  elements: ElementPick[];
  /** Whether ⌘ (macOS) or Ctrl was held when the drag ended: see `ElementPick.additive`. */
  additive?: boolean;
}

/**
 * A comment marker core draws over the dashboard. It carries no comment text: the plugin renders the
 * editor itself, into the container `getAnnotationAnchor` returns.
 */
export interface ComposerAnnotation {
  id: string;
  ref: ElementRef;
  point: ElementPoint;
  /** Pin text, for example "1". At most 3 characters are shown. */
  label: string;
  /** An active item also outlines its element; a staged one shows only its pin. */
  state: 'active' | 'staged';
  /**
   * Further elements one comment covers (⌘/Ctrl-click). Each is outlined as `ref` is, by its kind and the
   * item's state; the pin stays on `ref`. A ref that does not resolve is left out.
   */
  alsoRefs?: ElementRef[];
  /**
   * 'remove' marks an element picked with the Remove tool: its pin and outline use the error colour, the pin
   * carries a trash icon, and the outline stays drawn while staged.
   */
  tone?: 'remove';
  /** A Text pick's selection, drawn as a highlight on `ref`: solid while active, faint while staged. */
  textRects?: ElementRect[];
}

export interface RegionPick {
  ref: { kind: 'region'; regionId: string };
  /** The localised noun "Region"; the tab context is in `tabPath`. */
  label: string;
  /** 0..1 of the visible dashboard area at release. */
  rect: { x: number; y: number; width: number; height: number };
  /** The pin sits on the region's top-right corner. */
  point: { x: 1; y: 0 };
  tabPath: string[];
  /** Panels and variable controls (on a notebook, cells) the region overlaps with a positive area, at most 20. */
  intersects: Array<{ ref: ElementRef; label: string }>;
  timeRange: { from: string; to: string; timezone: string };
  /** Whether ⌘ (macOS) or Ctrl was held when the drag ended: see `ElementPick.additive`. */
  additive?: boolean;
}

export type RegionCapture =
  | { status: 'ready'; image: Blob; width: number; height: number; capturedAt: string }
  | {
      status: 'failed';
      reason: 'unsupported' | 'too_large' | 'timeout' | 'busy' | 'not_visible' | 'controls' | 'failed';
    };

export interface ComposerElement {
  ref: ElementRef;
  label: string;
  tabPath: string[];
}

export type ApplyOutcome<Spec = ComposerDashboardSpec> =
  | { status: 'applied'; appliedSpec: Spec; revision: number }
  | { status: 'aborted' | 'stale' | 'denied' | 'closed' | 'invalid'; message: string };

export interface ComposerApplyOptions {
  signal: AbortSignal;
  baseRevision: number;
  /**
   * Notebooks only: what to do with panel looks the person reading changed during the session (Undo passes
   * 'discard'). Defaults to 'keep', which is how changes made before entry are resolved too.
   */
  viewOnlyChanges?: 'keep' | 'discard';
}

/**
 * How the one save a notebook session makes on exit ended. 'unchanged' when nothing was left to write.
 * On 'conflict' core also shows the notebook's own conflict prompt, unless the person has navigated away.
 */
interface ComposerSaveOutcome {
  status: 'saved' | 'save_failed' | 'conflict' | 'unchanged';
  /** The autosave's error text: translated for a conflict, the raw API error for a failed save. */
  message?: string;
}

/**
 * Why a session ended, as `signal.reason` reports it once the signal has aborted. A path that names no
 * reason leaves the signal's default reason, which is not one of these.
 */
export type ComposerExitReason =
  | 'sidebar_closed'
  | 'toolbar_button'
  | 'mode_change'
  | 'manual_edit'
  | 'navigation'
  | 'flag_off'
  | 'plugin_exit';

/** What a session reports once it has ended. Dashboards never save, so theirs carries no `save`. */
export interface ComposerExitResult {
  save?: ComposerSaveOutcome;
}

export interface ComposerSessionAPI<Spec = ComposerDashboardSpec> {
  readonly target: ComposerTarget;
  /** Aborted on exit, navigation away, scene deactivation or flag-off. Its `reason` is a `ComposerExitReason`. */
  readonly signal: AbortSignal;

  /** The tools this session offers, in display order. */
  readonly tools: readonly ComposerTool[];
  /**
   * The tool picks use. 'select' at entry. Null while a session entered with `optionalTool` has none selected:
   * the dashboard works as it does without Composer, and `pickElement` resolves null at once.
   */
  readonly tool: ComposerTool | null;
  /**
   * Changes the tool. A pending pick stays pending and continues with the new tool. Null, on a session entered
   * with `optionalTool`, clears the tool and cancels a pending pick; on any other session it is ignored. On such
   * a session, a tool that would put the dashboard in Composer when it cannot enter now (a panel editor or
   * settings is open) is refused, and the tool stays as it was. Core clears the tool itself when the dashboard
   * leaves Composer some other way.
   */
  setTool(tool: ComposerTool | null): void;
  /** Fires when the tool changes, with null when it is cleared. Returns an unsubscribe. */
  onToolChange(listener: (tool: ComposerTool | null) => void): () => void;
  /**
   * A container over the visible part of the dashboard body, for the plugin to portal its tools bar into. It
   * takes no pointer events itself and is left out of hit-testing and region captures, so whatever the
   * plugin renders in it stays usable. Null once the session has ended.
   */
  getToolsHost(): HTMLElement | null;

  /**
   * Resolves with the clicked element, or, when the user drags while it is pending, with a region or the
   * elements the drag covers (`options.drag`). A drag starts after 8 CSS px of movement on either axis; less
   * stays a click. A region needs at least 8x8. A press on a tab header switches tabs. With the Screenshot
   * tool, only a drag picks, and always a region.
   * Null when cancelled (Escape, `signal`, pause or session end). Cancelling a drag keeps the pick pending.
   */
  pickElement(
    signal: AbortSignal,
    options?: PickElementOptions
  ): Promise<ElementPick | ElementsPick | RegionPick | null>;
  /**
   * Draws a region only: a plain click does nothing. Kept for compatibility; `pickElement` draws regions
   * on drag too.
   */
  pickRegion(signal: AbortSignal): Promise<RegionPick | null>;
  /**
   * Renders a region as an image, WebP where the browser encodes it, longest edge at most 1568px. One
   * capture runs at a time ('busy' otherwise), and picking and tab switching wait for it. 'not_visible'
   * unless the region is fully in view on a selected tab (reveal it, then retry); scrolling during a
   * capture also ends it as 'not_visible'. 'controls' when it overlaps the dashboard's own buttons (time
   * picker, refresh, share, mode); variables are captured. 'too_large' when the dashboard would render past
   * 16 megapixels, 'unsupported' for tainted or cross-origin content, 'timeout' after 10 s (a late result is
   * dropped).
   */
  captureRegion(regionId: string, signal: AbortSignal): Promise<RegionCapture>;
  /** Not supported in M1: returns []. */
  listElements(): ComposerElement[];
  highlight(target: ElementRef | null): void;
  /**
   * Paused while the Assistant runs a turn that edits the document: picking and pins are disabled. Turning
   * Composer off, or switching it to Viewing, asks for confirmation while the session is paused, because
   * either stops that turn.
   */
  setPaused(paused: boolean): void;
  /**
   * The Assistant runs a turn while picking and pins stay available, so comments made meanwhile wait for
   * the next message. Turning Composer off or switching to Viewing asks for confirmation, as when paused.
   * Picks and pins follow the elements the turn moves; a pin whose element the turn removes is not drawn.
   */
  setWorking(working: boolean): void;

  /**
   * Replaces the drawn annotations. Each is a comment-bubble pin whose tail (its square bottom-left corner)
   * sits on the item's point; active pins are drawn slightly larger. Pins are disabled while paused.
   */
  setAnnotations(items: ComposerAnnotation[]): void;
  /** Fires with the item id when its pin is clicked or activated with Enter or Space. Returns an unsubscribe. */
  onAnnotationClick(listener: (id: string) => void): () => void;
  /**
   * Fires with the item id when a pin gains pointer hover or keyboard focus, and with null when it loses
   * it. Ignored while paused. Returns an unsubscribe.
   */
  onAnnotationHover(listener: (id: string | null) => void): () => void;
  /**
   * A stable, one-pixel container for the plugin to portal its editor or a read-only preview into. Works
   * for active and staged items alike. It sits at the pin's visual centre (half a pin right of and above
   * the tail on the item's point), clamped to the viewport and to at least one spacing step below the sticky
   * controls, so a popover placed beside it sits beside the pin, and it follows scroll, resize and layout
   * like the pin. That includes a variable's or a layer's pin, whose editor opens below the controls, not
   * beside it. The container sits in a host that clips what lies above the controls, so an editor never
   * covers them, and Floating UI treats the host as the boundary a popover flips within. An active item's
   * anchor (the open editor) stays at the nearest visible edge while its element is scrolled away or under
   * the sticky controls; a staged item's is hidden (`display: none`) then. The container takes no pointer
   * events, since it sits over the pin: content that should take them sets `pointer-events: auto`. Core does
   * no collision handling of its own and never reads, styles or clears the content. Null when the item is
   * not set or does not resolve.
   */
  getAnnotationAnchor(id: string): HTMLElement | null;
  /**
   * Scrolls the item's element into view in the dashboard's scroll container, keeping the pin's point
   * visible. Smooth unless the user prefers reduced motion. No-op for an unknown id, a closed session,
   * or an element in a tab that is not selected (tab switching is M3 navigation).
   */
  revealAnnotation(id: string): void;

  /**
   * The document and its revision. A dashboard's revision counts definition changes; a notebook's counts
   * changes to its edit history (applies, undo, redo), so query refreshes never make a read stale.
   */
  readSpec(): Promise<{ spec: Spec; revision: number }>;
  applySpec(spec: Spec, opts: ComposerApplyOptions): Promise<ApplyOutcome<Spec>>;
  /**
   * Whether the dashboard is in Editing, where Composer writes. Over Viewing, an `applySpec` first switches
   * the dashboard to Editing, as an Assistant edit from Viewing starts Agent editing. With no tool selected, the
   * user may edit by hand meanwhile, and a write prepared before such an edit is refused as 'stale'. False
   * while a panel editor or settings is open, and once the session has ended.
   */
  readonly canWrite: boolean;
  /** Fires when `canWrite` changes (Viewing and Editing switched). Returns an unsubscribe. */
  onCanWriteChange(listener: (canWrite: boolean) => void): () => void;

  /**
   * Leaves Composer. A dashboard session never saves or discards and returns nothing. A notebook keeps its
   * autosave paused for the session, so leaving makes the one save of everything applied, and this
   * resolves with its outcome (the same result as `closed`).
   */
  exit(reason?: ComposerExitReason): void | Promise<ComposerExitResult>;
  /**
   * Resolves once, after the session has ended by any path (exit, navigation away, disposal or flag-off)
   * and a notebook's exit save has settled.
   */
  readonly closed: Promise<ComposerExitResult>;
  /**
   * Notebooks only, after the session ended: retries a failed exit save once. A conflict is not retried
   * here (overwriting is the notebook's own conflict prompt), so it resolves with 'conflict' again.
   */
  retrySave?(): Promise<ComposerExitResult>;
}
