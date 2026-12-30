import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createTheme } from '@grafana/data';
import { locationService } from '@grafana/runtime';
import {
  CustomVariable,
  LocalValueVariable,
  SceneVariableSet,
  VizPanel,
  dataLayers,
  sceneGraph,
} from '@grafana/scenes';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { type DashboardScene } from '../scene/DashboardScene';
import { isComposerMode } from '../scene/dashboardModes';
import { DashboardGridItem } from '../scene/layout-default/DashboardGridItem';
import { DefaultGridLayoutManager } from '../scene/layout-default/DefaultGridLayoutManager';
import { TabItem } from '../scene/layout-tabs/TabItem';
import { TabsLayoutManager } from '../scene/layout-tabs/TabsLayoutManager';
import { transformSaveModelToScene } from '../serialization/transformSaveModelToScene';
import { getCloneKey } from '../utils/clone';

import { ComposerOverlay } from './ComposerOverlay';
import { ComposerSession } from './ComposerSession';
import { cropToBlob, releaseCanvas, renderNode } from './raster';
import { type ComposerAnnotation } from './types';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

jest.mock('./raster', () => ({
  renderNode: jest.fn(),
  cropToBlob: jest.fn(),
  releaseCanvas: jest.fn(),
}));

jest.mock('../saving/createDetectChangesWorker', () => ({
  createWorker: () => ({ postMessage: jest.fn(), terminate: jest.fn(), onmessage: null }),
}));

// jsdom has no PointerEvent, so fireEvent would drop clientX, button and shiftKey from pointer events.
if (typeof window.PointerEvent === 'undefined') {
  class PointerEventPolyfill extends MouseEvent {
    public readonly pointerId: number;
    constructor(type: string, init: PointerEventInit = {}) {
      super(type, init);
      this.pointerId = init.pointerId ?? 1;
    }
  }
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- enough of PointerEvent for these tests
  window.PointerEvent = PointerEventPolyfill as unknown as typeof PointerEvent;
}

let deactivate = () => {};
let panelRoot: HTMLElement | undefined;
const originalElementsFromPoint = document.elementsFromPoint;
/** Where the stand-in panel sits in the viewport; everything else measures as the full viewport. */
let panelRect = { left: 100, top: 200, width: 400, height: 300 };
/** Where the dashboard content (the overlay and its container) sits. */
let contentRect = { left: 0, top: 0, width: 1024, height: 768 };
/** Where the dashboard body's scroll container sits: over the whole content unless a test moves it. */
let bodyRect: typeof contentRect | undefined;
/** Where an extension sidebar element sits: none unless a test places one. */
let sidebarRect = { left: 0, top: 0, width: 0, height: 0 };

beforeEach(() => {
  setTestFlags({ dashboardNewLayouts: true, 'grafana.dashboardPreviewMode': true, 'grafana.dashboardComposer': true });
  locationService.replace('/d/overlay-test');
  panelRect = { left: 100, top: 200, width: 400, height: 300 };
  contentRect = { left: 0, top: 0, width: 1024, height: 768 };
  sidebarRect = { left: 0, top: 0, width: 0, height: 0 };
  bodyRect = undefined;
  jest.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const { left, top, width, height } = this.hasAttribute('data-viz-panel-key')
      ? panelRect
      : this.hasAttribute('data-extension-sidebar')
        ? sidebarRect
        : this.getAttribute('role') === 'tooltip'
          ? { left: 0, top: 0, width: 200, height: 24 }
          : this.getAttribute('data-testid') === 'data-testid dashboard controls'
            ? { left: 0, top: 0, width: 1024, height: 64 }
            : this.getAttribute('data-dashboard-element-type') === 'variable'
              ? { left: 20, top: 10, width: 200, height: 40 }
              : this.hasAttribute('data-dashboard-actions')
                ? { left: 600, top: 10, width: 400, height: 40 }
                : this.getAttribute('data-testid') === 'data-testid DashboardSidebarSplitter body container'
                  ? (bodyRect ?? contentRect)
                  : contentRect;
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- a measured rect without toJSON
    return { left, top, width, height, right: left + width, bottom: top + height, x: left, y: top } as DOMRect;
  });
});

afterEach(() => {
  deactivate();
  deactivate = () => {};
  panelRoot?.remove();
  document.elementsFromPoint = originalElementsFromPoint;
  jest.restoreAllMocks();
  setTestFlags({});
});

function setup(configure?: (scene: DashboardScene) => void, { optionalTool = false } = {}) {
  const scene = transformSaveModelToScene({
    dashboard: {
      title: 'Overlay',
      uid: 'overlay-test',
      version: 1,
      schemaVersion: 39,
      panels: [{ id: 3, type: 'text', title: 'Latency', gridPos: { x: 0, y: 0, w: 12, h: 8 } }],
      annotations: {
        list: [
          {
            builtIn: 1,
            iconColor: 'rgba(0, 211, 255, 1)',
            enable: false,
            hide: true,
            name: 'Annotations & Alerts',
            type: 'dashboard',
            datasource: { uid: '-- Grafana --', type: 'grafana' },
          },
        ],
      },
    },
    meta: { canEdit: true, canSave: true },
  });
  configure?.(scene);
  deactivate = scene.activate();
  const session = ComposerSession.enter(scene, { optionalTool });

  // A stand-in for the rendered VizPanel root under the pointer.
  panelRoot = document.createElement('div');
  panelRoot.setAttribute('data-viz-panel-key', 'panel-3');
  const panelContent = document.createElement('span');
  panelRoot.appendChild(panelContent);
  document.body.appendChild(panelRoot);
  document.elementsFromPoint = () => [screen.getByTestId('dashboard-composer-overlay'), panelContent];

  render(<ComposerOverlay session={session} />);
  const startPick = () => {
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickElement(new AbortController().signal);
    });
    return pick;
  };
  const annotate = (items: ComposerAnnotation[]) => act(() => session.setAnnotations(items));
  return { scene, session, startPick, annotate };
}

/** Moves panel 3 onto the second of two tabs, with the first one selected, and expands it. */
function expandPanelOnUnselectedTab(scene: DashboardScene) {
  const latency = new VizPanel({ key: 'panel-3', title: 'Latency', pluginId: 'text' });
  scene.setState({
    body: new TabsLayoutManager({
      tabs: [
        new TabItem({ title: 'Overview' }),
        new TabItem({ title: 'Details', layout: DefaultGridLayoutManager.fromVizPanels([latency]) }),
      ],
    }),
    viewPanel: 'panel-3',
  });
}

/** Repeats panel 3 once, for the server web-2, as the repeat clone `panel-3-clone-1`. */
function addLatencyRepeat(scene: DashboardScene) {
  const source = sceneGraph.findByKey(scene, 'panel-3');
  if (!(source instanceof VizPanel) || !(source.parent instanceof DashboardGridItem)) {
    throw new Error('expected the panel in a grid item');
  }
  const clone = source.clone({
    key: getCloneKey('panel-3', 1),
    repeatSourceKey: 'panel-3',
    $variables: new SceneVariableSet({
      variables: [new LocalValueVariable({ name: 'server', value: 'web-2', text: 'web-2' })],
    }),
  });
  source.parent.setState({ repeatedPanels: [clone] });
}

/** A stand-in for the rendered root of the repeat clone from `addLatencyRepeat`. */
function createRepeatRoot({ left = 600, top = 200, width = 400, height = 300 } = {}): HTMLElement {
  const root = document.createElement('div');
  root.setAttribute('data-viz-panel-key', 'panel-3-clone-1');
  root.textContent = 'checkout-api 500';
  root.getBoundingClientRect = () =>
    ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top }) as DOMRect;
  return root;
}

const nextFrame = () => act(() => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())));

const item = (overrides: Partial<ComposerAnnotation> = {}): ComposerAnnotation => ({
  id: 'a',
  ref: { kind: 'panel', panelId: 3 },
  point: { x: 0.25, y: 0.5 },
  label: '1',
  state: 'active',
  ...overrides,
});

/** Makes `element` a vertical scroll container scrolled to `top`; returns its `scrollBy`. */
function makeScrollable(element: HTMLElement, { top = 0, height = 500, contentHeight = 2000 } = {}) {
  element.style.overflowY = 'auto';
  Object.defineProperty(element, 'clientHeight', { configurable: true, value: height });
  Object.defineProperty(element, 'scrollHeight', { configurable: true, value: contentHeight });
  Object.defineProperty(element, 'scrollTop', { configurable: true, writable: true, value: top });
  const scrollBy = jest.fn();
  element.scrollBy = scrollBy;
  return scrollBy;
}

/**
 * The dashboard body's scroll container beside the overlay, holding the panel, as the sidebar layout
 * renders it: the body scrolls in it while the overlay stays put.
 */
function mountDashboardBody(): HTMLElement {
  const body = document.createElement('div');
  body.setAttribute('data-testid', 'data-testid DashboardSidebarSplitter body container');
  const overlayRoot = screen.getByTestId('dashboard-composer-overlay').closest('[data-composer-capture-exclude]');
  overlayRoot!.parentElement!.appendChild(body);
  body.appendChild(panelRoot!);
  makeScrollable(body, { height: 768 });
  return body;
}

describe('cursors', () => {
  /** What the overlay covers, where it sets its cursors. */
  const coveredContainer = () =>
    screen.getByTestId('dashboard-composer-overlay').closest('[data-composer-capture-exclude]')!.parentElement!;

  it('leaves the dashboard its own cursors with no tool, and sets the tool cursor once one is selected', () => {
    const { session, startPick } = setup(undefined, { optionalTool: true });
    expect(coveredContainer().classList).toHaveLength(0);

    act(() => session.setTool('select'));
    void startPick();
    expect(coveredContainer().classList.length).toBeGreaterThan(0);

    act(() => session.setTool(null));
    expect(coveredContainer().classList).toHaveLength(0);
  });
});

describe('picking', () => {
  it('resolves a click on a panel to its panel id and the normalised click point', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerMove(overlay, { clientX: 200, clientY: 350 });
    fireEvent.click(overlay, { clientX: 200, clientY: 350 });

    await expect(pick).resolves.toEqual({
      ref: { kind: 'panel', panelId: 3 },
      additive: false,
      label: 'Latency',
      tabPath: [],
      point: { x: 0.25, y: 0.5 },
    });
  });

  it('keeps the hover outline of a partly visible panel inside the overlay', () => {
    const { startPick } = setup();
    panelRect = { left: 700, top: 600, width: 400, height: 300 };
    startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerMove(overlay, { clientX: 800, clientY: 650 });

    expect(screen.getByTestId('composer-hover')).toHaveStyle({
      top: '600px',
      left: '700px',
      width: '324px',
      height: '168px',
    });
  });

  it('keeps Composer open on Escape', async () => {
    const { scene, session, startPick } = setup();
    const modeBefore = scene.state.mode;
    const resolved = jest.fn();
    startPick().then(resolved);

    const escape = fireEvent.keyDown(window, { key: 'Escape' });
    await act(async () => {});

    expect(escape).toBe(false); // swallowed, so exit edit and close view panel do not see it either
    expect(resolved).not.toHaveBeenCalled();
    expect(session.isClosed).toBe(false);
    expect(session.getOverlayState().picking).toBe(true);
    expect(scene.state.mode).toBe(modeBefore);
  });

  it('cancels a drag on Escape and keeps the tool, on a session that can have no tool', async () => {
    const { scene, session, startPick } = setup(undefined, { optionalTool: true });
    act(() => session.setTool('select'));
    const resolved = jest.fn();
    startPick().then(resolved);
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0, shiftKey: true });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });

    fireEvent.keyDown(window, { key: 'Escape' });
    await act(async () => {});
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();

    const escape = fireEvent.keyDown(window, { key: 'Escape' });
    await act(async () => {});

    expect(escape).toBe(false);
    expect(session.tool).toBe('select');
    expect(resolved).not.toHaveBeenCalled();
    expect(session.getOverlayState().picking).toBe(true);
    expect(isComposerMode(scene.state)).toBe(true);
    expect(session.isClosed).toBe(false);
  });

  it('keeps the tool on Escape with no pick pending, such as while a comment is written', async () => {
    const { scene, session } = setup(undefined, { optionalTool: true });
    act(() => session.setTool('select'));
    expect(session.getOverlayState().picking).toBe(false);

    const escape = fireEvent.keyDown(window, { key: 'Escape' });
    await act(async () => {});

    // Swallowed, so the dashboard's own Escape handlers don't see it either.
    expect(escape).toBe(false);
    expect(session.tool).toBe('select');
    expect(isComposerMode(scene.state)).toBe(true);
    expect(session.isClosed).toBe(false);
  });

  it('leaves Escape to the dashboard while no tool is selected', () => {
    const { session } = setup(undefined, { optionalTool: true });
    expect(session.tool).toBeNull();

    expect(fireEvent.keyDown(window, { key: 'Escape' })).toBe(true);
  });

  it('cancels a drag on Escape and keeps Composer open', async () => {
    const { session, startPick } = setup();
    const resolved = jest.fn();
    startPick().then(resolved);
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0, shiftKey: true });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });
    expect(screen.getByTestId('composer-region-draft')).toBeInTheDocument();

    fireEvent.keyDown(window, { key: 'Escape' });
    fireEvent.keyDown(window, { key: 'Escape' });
    await act(async () => {});

    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    expect(resolved).not.toHaveBeenCalled();
    expect(session.isClosed).toBe(false);
  });

  it('leaves Escape and pointer events inside an annotation anchor to the plugin', async () => {
    const { session, startPick, annotate } = setup();
    annotate([item()]);
    const editor = document.createElement('textarea');
    session.getAnnotationAnchor('a')!.appendChild(editor);
    const resolved = jest.fn();
    const pick = startPick();
    pick.then(resolved);

    const escape = fireEvent.keyDown(editor, { key: 'Escape' });
    fireEvent.pointerMove(editor, { clientX: 200, clientY: 350 });
    fireEvent.pointerDown(editor, { clientX: 200, clientY: 350 });
    fireEvent.click(editor, { clientX: 200, clientY: 350 });
    await act(async () => {});

    expect(escape).toBe(true); // not prevented by the overlay
    expect(resolved).not.toHaveBeenCalled();
    expect(session.getOverlayState().picking).toBe(true);

    const outside = fireEvent.keyDown(document.body, { key: 'Escape' });
    await act(async () => {});

    expect(outside).toBe(false); // outside the anchor the overlay still swallows it, and stays open
    expect(resolved).not.toHaveBeenCalled();
    expect(session.isClosed).toBe(false);

    act(() => {
      session.exit();
    });
    await expect(pick).resolves.toBeNull();
  });
});

describe('annotations', () => {
  it('places a numbered pin at the element-relative point and outlines only active items', () => {
    const { annotate } = setup();
    annotate([item(), item({ id: 'b', label: '1234', point: { x: 1, y: 0 }, state: 'staged' })]);

    const pin = screen.getByRole('button', { name: 'Comment 1' });
    expect(pin).toHaveStyle({ left: '200px', top: '350px' });
    expect(pin).toHaveTextContent('1');
    expect(screen.getByRole('button', { name: 'Comment 123' })).toHaveStyle({ left: '500px', top: '200px' });

    expect(screen.getByTestId('composer-annotation-outline-a')).toHaveStyle({
      left: '100px',
      top: '200px',
      width: '400px',
      height: '300px',
    });
    expect(screen.queryByTestId('composer-annotation-outline-b')).not.toBeInTheDocument();
  });

  it('follows the element when it moves', async () => {
    const { annotate } = setup();
    annotate([item()]);
    panelRect = { ...panelRect, top: 100 };

    fireEvent.scroll(window);
    await nextFrame();

    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ top: '250px' });
  });

  it('hides items whose element no longer resolves', () => {
    const { session, annotate } = setup();
    annotate([item({ ref: { kind: 'panel', panelId: 99 } })]);
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
    expect(screen.queryByTestId('composer-annotation-outline-a')).not.toBeInTheDocument();
    expect(session.getAnnotationAnchor('a')).toBeNull();
  });

  it('draws pins as comment bubbles in Grafana blue, with the tail on the point', () => {
    const { annotate } = setup();
    annotate([item(), item({ id: 'b', label: '2', state: 'staged', point: { x: 1, y: 0 } })]);
    const theme = createTheme();
    const active = screen.getByRole('button', { name: 'Comment 1' });
    const staged = screen.getByRole('button', { name: 'Comment 2' });

    // The box's bottom-left corner is the tail: placed on the point and lifted by the pin's own height.
    expect(active).toHaveStyle({ left: '200px', top: '350px' });
    expect(staged).toHaveStyle({ left: '500px', top: '200px' });
    const style = getComputedStyle(staged);
    expect(style.transform).toBe('translateY(-100%)');
    expect(style.borderRadius).toBe('50% 50% 50% 0');
    // As the browser reports colours.
    const asCss = (color: string) => {
      const probe = document.createElement('div');
      probe.style.color = color;
      return probe.style.color;
    };
    expect(style.backgroundColor).toBe(asCss(theme.colors.info.main));
    expect(style.color).toBe(asCss(theme.colors.info.contrastText));
    expect(style.boxShadow).toContain(`0 0 0 2px ${theme.colors.background.primary}`);

    // Active pins are a size up.
    expect(style.width).toBe('26px');
    expect(getComputedStyle(active).width).toBe('28px');
    expect(active).toHaveAttribute('data-state', 'active');
    expect(staged).toHaveAttribute('data-state', 'staged');
  });

  it('reports pin clicks and keyboard activation', async () => {
    const { session, annotate } = setup();
    const listener = jest.fn();
    const unsubscribe = session.onAnnotationClick(listener);
    annotate([item()]);
    const pin = screen.getByRole('button', { name: 'Comment 1' });

    await userEvent.click(pin);
    pin.focus();
    await userEvent.keyboard('{Enter}');
    await userEvent.keyboard(' ');
    expect(listener.mock.calls).toEqual([['a'], ['a'], ['a']]);

    unsubscribe();
    await userEvent.click(pin);
    expect(listener).toHaveBeenCalledTimes(3);
  });

  it('scrolls the comment into view first when its pin is held at the edge, and only then', async () => {
    const { session, annotate } = setup();
    const listener = jest.fn();
    session.onAnnotationClick(listener);
    annotate([item()]);
    const scrollIntoView = jest.fn();
    panelRoot!.scrollIntoView = scrollIntoView;

    // In view: the pin opens its comment where it is.
    await userEvent.click(screen.getByRole('button', { name: 'Comment 1' }));
    expect(scrollIntoView).not.toHaveBeenCalled();

    // Scrolled below the viewport: the pin waits at the edge, and a click brings the panel back first.
    panelRect = { ...panelRect, top: 1200 };
    fireEvent.scroll(window);
    await nextFrame();
    await userEvent.click(screen.getByRole('button', { name: 'Comment 1' }));
    expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'nearest', inline: 'nearest' });
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('reports pin hover and focus, and their end, until unsubscribed', () => {
    const { session, annotate } = setup();
    const listener = jest.fn();
    const unsubscribe = session.onAnnotationHover(listener);
    annotate([item(), item({ id: 'b', label: '2', state: 'staged' })]);
    const staged = screen.getByRole('button', { name: 'Comment 2' });

    fireEvent.pointerEnter(staged);
    fireEvent.pointerLeave(staged);
    act(() => staged.focus());
    act(() => staged.blur());
    expect(listener.mock.calls).toEqual([['b'], [null], ['b'], [null]]);

    unsubscribe();
    fireEvent.pointerEnter(staged);
    expect(listener).toHaveBeenCalledTimes(4);
  });

  it('ignores pin hover while paused', () => {
    const { session, annotate } = setup();
    const listener = jest.fn();
    session.onAnnotationHover(listener);
    annotate([item()]);
    const pin = screen.getByRole('button', { name: 'Comment 1' });

    act(() => session.setPaused(true));
    fireEvent.pointerEnter(pin);
    fireEvent.pointerLeave(pin);
    expect(listener).not.toHaveBeenCalled();

    act(() => session.setPaused(false));
    fireEvent.pointerEnter(pin);
    expect(listener).toHaveBeenCalledWith('a');
  });

  it('releases hover and click listeners when the session ends', () => {
    const { session } = setup();
    // The unsubscribe reports whether the listener was still registered (Set#delete), which tells a
    // released listener apart from one a closed session merely ignores.
    const probe = session.onAnnotationHover(jest.fn());
    expect(probe()).toBe(true);
    expect(probe()).toBe(false);

    const unsubscribeHover = session.onAnnotationHover(jest.fn());
    const unsubscribeClick = session.onAnnotationClick(jest.fn());
    act(() => {
      session.exit();
    });

    expect(unsubscribeHover()).toBe(false);
    expect(unsubscribeClick()).toBe(false);
  });

  it('gives staged items an anchor too', () => {
    const { session, annotate } = setup();
    annotate([item({ state: 'staged' })]);
    expect(session.getAnnotationAnchor('a')).toBeInstanceOf(HTMLElement);
  });

  it('keeps pins visible but inert while paused', async () => {
    const { session, annotate } = setup();
    const listener = jest.fn();
    session.onAnnotationClick(listener);
    annotate([item()]);

    act(() => session.setPaused(true));
    const pin = screen.getByRole('button', { name: 'Comment 1' });
    expect(pin).toHaveAttribute('aria-disabled', 'true');
    await userEvent.click(pin);
    expect(listener).not.toHaveBeenCalled();

    act(() => session.setPaused(false));
    expect(pin).not.toHaveAttribute('aria-disabled');
    await userEvent.click(pin);
    expect(listener).toHaveBeenCalledWith('a');
  });

  it('keeps one anchor at the pin centre, across scroll and updates, until removed', async () => {
    const { session, annotate } = setup();
    expect(session.getAnnotationAnchor('a')).toBeNull();
    annotate([item()]);

    const anchor = session.getAnnotationAnchor('a')!;
    const content = document.createElement('div');
    anchor.appendChild(content);
    await nextFrame();
    const pin = screen.getByRole('button', { name: 'Comment 1' });
    expect(screen.getByTestId('dashboard-composer-overlay').parentElement).toContainElement(anchor);
    // The pin's tail tip is on the point (200, 350); the anchor is at its visual centre, half an active
    // (28px) pin right of and above the tail.
    expect(pin).toHaveStyle({ left: '200px', top: '350px' });
    expect(anchor).toHaveStyle({ position: 'absolute', left: '214px', top: '336px' });
    // It sits over the pin, so a click or hover on the pin's centre must reach the pin.
    expect(anchor).toHaveStyle({ pointerEvents: 'none' });

    // Follows the element like the pin does.
    panelRect = { ...panelRect, top: 50 };
    fireEvent.scroll(window);
    await nextFrame();
    expect(pin).toHaveStyle({ left: '200px', top: '200px' });
    expect(anchor).toHaveStyle({ left: '214px', top: '186px' });

    // The element is partly visible but the point is above the overlay: the pin, and the anchor with it,
    // stays inside the overlay.
    panelRect = { ...panelRect, top: -200 };
    fireEvent.scroll(window);
    await nextFrame();
    expect(pin).toHaveStyle({ top: '28px' });
    expect(anchor).toHaveStyle({ left: '214px', top: '14px' });
    expect(anchor).not.toHaveStyle({ display: 'none' });

    annotate([item({ label: '2', state: 'staged' })]);
    expect(session.getAnnotationAnchor('a')).toBe(anchor);
    expect(anchor).toContainElement(content);

    annotate([]);
    expect(anchor.isConnected).toBe(false);
    expect(session.getAnnotationAnchor('a')).toBeNull();
  });

  it('hides a staged anchor while its element is entirely off-screen or no longer resolves', async () => {
    const { session, annotate } = setup();
    annotate([item({ state: 'staged' })]);
    const anchor = session.getAnnotationAnchor('a')!;
    await nextFrame();
    expect(anchor).not.toHaveStyle({ display: 'none' });

    panelRect = { ...panelRect, top: -1000 };
    fireEvent.scroll(window);
    await nextFrame();
    expect(anchor).toHaveStyle({ display: 'none' });

    panelRect = { ...panelRect, top: 200 };
    fireEvent.scroll(window);
    await nextFrame();
    expect(anchor).not.toHaveStyle({ display: 'none' });

    annotate([item({ state: 'staged', ref: { kind: 'panel', panelId: 99 } })]);
    await nextFrame();
    expect(anchor).toHaveStyle({ display: 'none' });
    expect(anchor).toBeInTheDocument();
  });

  it('keeps an open comment’s anchor at the nearest visible edge while its element is off-screen', async () => {
    const { session, annotate } = setup();
    annotate([item()]);
    const anchor = session.getAnnotationAnchor('a')!;
    await nextFrame();

    // Scrolled far above the viewport: the editor stays at its top edge, where the pin is held (28px down).
    panelRect = { ...panelRect, top: -1000 };
    fireEvent.scroll(window);
    await nextFrame();
    expect(anchor).not.toHaveStyle({ display: 'none' });
    expect(anchor).toHaveStyle({ left: '214px', top: '14px' });

    // Far below it: at its bottom edge, where the pin is held.
    panelRect = { ...panelRect, top: 2000 };
    fireEvent.scroll(window);
    await nextFrame();
    expect(anchor).not.toHaveStyle({ display: 'none' });
    expect(anchor).toHaveStyle({ left: '214px', top: '754px' });

    // A comment that no longer resolves has nothing to point at.
    annotate([item({ ref: { kind: 'panel', panelId: 99 } })]);
    await nextFrame();
    expect(anchor).toHaveStyle({ display: 'none' });
  });

  describe('revealAnnotation', () => {
    it('scrolls an element that fits into view', () => {
      const { session, annotate } = setup();
      annotate([item()]);
      const scrollIntoView = jest.fn();
      panelRoot!.scrollIntoView = scrollIntoView;

      session.revealAnnotation('a');

      expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'nearest', inline: 'nearest' });
    });

    it('scrolls to an expanded panel whose tab is not the selected one', () => {
      const { session, annotate } = setup(expandPanelOnUnselectedTab);
      annotate([item()]);
      const scrollIntoView = jest.fn();
      panelRoot!.scrollIntoView = scrollIntoView;

      session.revealAnnotation('a');

      expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'nearest', inline: 'nearest' });
    });

    it('does not animate when the user prefers reduced motion', () => {
      const { session, annotate } = setup();
      annotate([item()]);
      const scrollIntoView = jest.fn();
      panelRoot!.scrollIntoView = scrollIntoView;
      jest.spyOn(window, 'matchMedia').mockImplementation(
        (query) =>
          // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only `matches` is read
          ({ matches: query === '(prefers-reduced-motion: reduce)' }) as MediaQueryList
      );

      session.revealAnnotation('a');

      expect(scrollIntoView).toHaveBeenCalledWith(expect.objectContaining({ behavior: 'auto' }));
    });

    it('centres the pin point of a tall element in its scroll container', () => {
      const { session, annotate } = setup();
      annotate([item()]);
      panelRect = { left: 100, top: 200, width: 400, height: 2000 };
      const container = document.createElement('div');
      container.style.overflowY = 'auto';
      Object.defineProperty(container, 'scrollHeight', { value: 4000 });
      Object.defineProperty(container, 'clientHeight', { value: 768 });
      container.scrollBy = jest.fn();
      document.body.appendChild(container);
      container.appendChild(panelRoot!);
      const documentScroll = jest.fn();
      document.documentElement.scrollBy = documentScroll;

      session.revealAnnotation('a');

      // Point at 200 + 0.5 * 2000 = 1200, visible centre at 384.
      expect(container.scrollBy).toHaveBeenCalledWith({ top: 816, behavior: 'smooth' });
      expect(documentScroll).not.toHaveBeenCalled();
      // jsdom has no Element#scrollBy; drop the stub again.
      Reflect.deleteProperty(document.documentElement, 'scrollBy');
      container.remove();
    });

    it('does nothing for an unknown id or a closed session', () => {
      const { session, annotate } = setup();
      annotate([item()]);
      const scrollIntoView = jest.fn();
      panelRoot!.scrollIntoView = scrollIntoView;

      session.revealAnnotation('missing');
      act(() => {
        session.exit();
      });
      session.revealAnnotation('a');

      expect(scrollIntoView).not.toHaveBeenCalled();
    });
  });

  it('removes anchors and pins when the session ends', () => {
    const { session, annotate } = setup();
    annotate([item()]);
    const anchor = session.getAnnotationAnchor('a')!;

    act(() => {
      session.exit();
    });

    expect(anchor.isConnected).toBe(false);
    expect(session.getAnnotationAnchor('a')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
  });
});

describe('regions', () => {
  const drag = (from: { x: number; y: number }, to: { x: number; y: number }, shiftKey = false) => {
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: from.x, clientY: from.y, button: 0, shiftKey });
    fireEvent.pointerMove(overlay, { clientX: to.x, clientY: to.y });
    fireEvent.pointerUp(overlay, { clientX: to.x, clientY: to.y });
    fireEvent.click(overlay, { clientX: to.x, clientY: to.y });
  };

  const track = <T,>(promise: Promise<T>) => {
    const settled = jest.fn();
    promise.then(settled);
    return settled;
  };

  it('resolves a Shift-drag during an element pick as a region', async () => {
    const { startPick } = setup();
    const pick = startPick();

    drag({ x: 150, y: 250 }, { x: 350, y: 450 }, true);

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region', regionId: expect.stringMatching(/^region-/) },
      label: 'Region',
      point: { x: 1, y: 0 },
      tabPath: [],
      rect: { x: 150 / 1024, y: 250 / 768, width: 200 / 1024, height: 200 / 768 },
      intersects: [{ ref: { kind: 'panel', panelId: 3 }, label: 'Latency' }],
      timeRange: { from: 'now-6h', to: 'now' },
    });
  });

  it('draws a dashed draft while dragging with the Region tool', async () => {
    const { session } = setup();
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(new AbortController().signal);
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 300, clientY: 150, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 100, clientY: 30 });
    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({
      left: '100px',
      top: '30px',
      width: '200px',
      height: '120px',
    });
    fireEvent.pointerUp(overlay, { clientX: 100, clientY: 30 });
    await expect(pick).resolves.toMatchObject({ ref: { kind: 'region' }, intersects: [] });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
  });

  it('resolves a plain drag during an element pick as a region', async () => {
    const { startPick } = setup();
    const pick = startPick();

    drag({ x: 150, y: 250 }, { x: 350, y: 450 });

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region' },
      rect: { x: 150 / 1024, y: 250 / 768, width: 200 / 1024, height: 200 / 768 },
    });
  });

  it('keeps a press with a small jitter an element click', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 203, clientY: 352 });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    fireEvent.pointerUp(overlay, { clientX: 203, clientY: 352 });
    fireEvent.click(overlay, { clientX: 203, clientY: 352 });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'panel', panelId: 3 } });
  });

  it('drops a drag too thin for a region without picking the element under it', async () => {
    const { session, startPick } = setup();
    const settled = track(startPick());

    drag({ x: 200, y: 300 }, { x: 205, y: 340 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().pickMode).toBe('element');
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
  });

  it('keeps a drag a drag even when it returns near where it started', async () => {
    const { session, startPick } = setup();
    const settled = track(startPick());
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 300, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 260, clientY: 300 });
    fireEvent.pointerUp(overlay, { clientX: 202, clientY: 301 });
    fireEvent.click(overlay, { clientX: 202, clientY: 301 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().pickMode).toBe('element');
  });

  it('ignores a small drag with the Region tool and swallows its click', async () => {
    const { session } = setup();
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(new AbortController().signal);
    });
    const settled = track(pick);

    drag({ x: 200, y: 300 }, { x: 205, y: 340 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().pickMode).toBe('region');
  });

  it('switches tabs on a press during an element pick instead of starting a drag', async () => {
    const { startPick } = setup();
    const settled = track(startPick());
    // A tab header in the dashboard container: the overlay lets the pointer through to it.
    const tab = document.createElement('button');
    tab.setAttribute('role', 'tab');
    const onTabClick = jest.fn();
    tab.addEventListener('click', onTabClick);
    screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!.appendChild(tab);
    document.elementsFromPoint = () => [tab];

    fireEvent.pointerDown(tab, { clientX: 10, clientY: 10, button: 0 });
    fireEvent.pointerMove(tab, { clientX: 60, clientY: 60 });
    fireEvent.pointerUp(tab, { clientX: 60, clientY: 60 });
    fireEvent.click(tab, { clientX: 60, clientY: 60 });
    await act(async () => {});

    expect(onTabClick).toHaveBeenCalledTimes(1);
    expect(settled).not.toHaveBeenCalled();
    tab.remove();
  });

  it('does nothing on a plain click with the Region tool', async () => {
    const { session } = setup();
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(new AbortController().signal);
    });
    const settled = track(pick);

    fireEvent.click(screen.getByTestId('dashboard-composer-overlay'), { clientX: 200, clientY: 350 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().pickMode).toBe('region');
  });

  it.each([
    ['Escape', () => fireEvent.keyDown(window, { key: 'Escape' })],
    ['pointer cancel', () => fireEvent.pointerCancel(screen.getByTestId('dashboard-composer-overlay'))],
    ['window blur', () => fireEvent.blur(window)],
    ['scroll', () => fireEvent.scroll(window)],
  ])('cancels the drag on %s and keeps the pick pending', async (_, cancel) => {
    const { startPick } = setup();
    const pick = startPick();
    const settled = track(pick);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0, shiftKey: true });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });
    expect(screen.getByTestId('composer-region-draft')).toBeInTheDocument();
    cancel();
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    await act(async () => {});

    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    expect(settled).not.toHaveBeenCalled();

    drag({ x: 150, y: 250 }, { x: 350, y: 450 }, true);
    await expect(pick).resolves.toMatchObject({ ref: { kind: 'region' } });
  });

  async function drawRegion(startPick: () => Promise<unknown>) {
    const pick = startPick();
    drag({ x: 150, y: 250 }, { x: 350, y: 450 }, true);
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    return (await pick) as { ref: { kind: 'region'; regionId: string } };
  }

  it('pins a region on its top-right corner, with a faint outline when staged and a solid one when active', async () => {
    const { startPick, annotate } = setup();
    const { ref } = await drawRegion(startPick);

    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 }, state: 'staged' })]);
    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '350px', top: '250px' });
    const outline = screen.getByTestId('composer-annotation-outline-r');
    expect(outline).toHaveAttribute('data-state', 'staged');
    expect(outline).toHaveStyle({ left: '150px', top: '250px', width: '200px', height: '200px' });

    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 }, state: 'active' })]);
    expect(screen.getByTestId('composer-annotation-outline-r')).toHaveAttribute('data-state', 'active');
  });

  it('stays on the content it was drawn over while the dashboard body scrolls under the overlay', async () => {
    const { startPick, annotate } = setup();
    const body = mountDashboardBody();
    try {
      const { ref } = await drawRegion(startPick);
      annotate([item({ id: 'r', ref, point: { x: 1, y: 0 }, state: 'active' })]);

      body.scrollTop = 100;
      fireEvent.scroll(body);
      await nextFrame();

      expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({ left: '150px', top: '150px' });
      expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '350px', top: '150px' });
    } finally {
      body.remove();
    }
  });

  it('stays on the dashboard content when the body is rebuilt and its scroll container replaced', async () => {
    const { startPick, annotate } = setup();
    const body = mountDashboardBody();
    const { ref } = await drawRegion(startPick);
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 }, state: 'active' })]);

    body.remove();
    const rebuilt = mountDashboardBody();
    try {
      rebuilt.scrollTop = 100;
      fireEvent.scroll(rebuilt);
      await nextFrame();

      expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({ left: '150px', top: '150px' });
    } finally {
      rebuilt.remove();
    }
  });

  it('names the tab it was drawn on and hides while another tab is selected', async () => {
    const overview = new TabItem({ title: 'Overview' });
    const errors = new TabItem({ title: 'Errors' });
    const tabs = new TabsLayoutManager({ tabs: [overview, errors] });
    const { startPick, annotate } = setup((scene) => scene.setState({ body: tabs }));
    const pick = startPick();
    drag({ x: 150, y: 250 }, { x: 350, y: 450 }, true);
    const region = await pick;
    expect(region).toMatchObject({ label: 'Region', tabPath: ['Overview'] });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- resolved as a region above
    const { ref } = region as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();

    act(() => tabs.switchToTab(errors));
    await nextFrame();
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
    expect(screen.queryByTestId('composer-annotation-outline-r')).not.toBeInTheDocument();

    act(() => tabs.switchToTab(overview));
    await nextFrame();
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();
  });

  it("names the expanded panel's tab and shows only while that panel is expanded", async () => {
    const { scene, startPick, annotate } = setup(expandPanelOnUnselectedTab);
    const pick = startPick();
    drag({ x: 150, y: 250 }, { x: 350, y: 450 }, true);
    const region = await pick;
    expect(region).toMatchObject({ label: 'Region', tabPath: ['Details'] });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- resolved as a region above
    const { ref } = region as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();

    act(() => scene.setState({ viewPanel: undefined }));
    await nextFrame();
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
    expect(screen.queryByTestId('composer-annotation-outline-r')).not.toBeInTheDocument();

    act(() => scene.setState({ viewPanel: 'panel-3' }));
    await nextFrame();
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();
  });

  it('hides a region drawn on the dashboard while a panel is expanded', async () => {
    const { scene, startPick, annotate } = setup();
    const { ref } = await drawRegion(startPick);
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();

    act(() => scene.setState({ viewPanel: 'panel-3' }));
    await nextFrame();

    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
  });

  it('passes clicks on tab headers through, so other tabs can be annotated', () => {
    setup();
    // A tab header in the dashboard container: the overlay lets the pointer through to it.
    const tab = document.createElement('button');
    tab.setAttribute('role', 'tab');
    const onTabClick = jest.fn();
    tab.addEventListener('click', onTabClick);
    screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!.appendChild(tab);
    document.elementsFromPoint = () => [tab];

    fireEvent.click(tab, { clientX: 10, clientY: 10 });

    expect(onTabClick).toHaveBeenCalledTimes(1);
    tab.remove();
  });

  it('stretches over content that overflows its container, so tall regions are drawn whole', async () => {
    const { session, annotate } = setup();
    const overlayRoot = screen.getByTestId('dashboard-composer-overlay').parentElement!;
    const container = overlayRoot.parentElement!;
    Object.defineProperties(container, {
      clientHeight: { value: 768, configurable: true },
      clientWidth: { value: 1024, configurable: true },
    });
    // The dashboard body overflows the container down to 2400px.
    const body = document.createElement('div');
    Object.defineProperties(body, {
      offsetTop: { value: 64 },
      offsetHeight: { value: 700 },
      scrollHeight: { value: 2336 },
      offsetLeft: { value: 0 },
      offsetWidth: { value: 1024 },
      scrollWidth: { value: 1024 },
    });
    container.appendChild(body);
    // jsdom does not lay out: report the stretched overlay the way a browser would.
    contentRect = { ...contentRect, height: 2400 };
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(new AbortController().signal);
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 1900 });
    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({ top: '250px', height: '1650px' });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 1900 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);
    await nextFrame();

    expect(overlayRoot.style.minHeight).toBe('2400px');
    expect(overlayRoot.style.minWidth).toBe('');
    expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({
      left: '150px',
      top: '250px',
      width: '200px',
      height: '1650px',
    });
    body.remove();
  });

  it('forces no minimum size on the overlay while the content fits its container', async () => {
    const { startPick } = setup();
    startPick();
    const overlayRoot = screen.getByTestId('dashboard-composer-overlay').parentElement!;
    const container = overlayRoot.parentElement!;
    Object.defineProperties(container, {
      clientHeight: { value: 768, configurable: true },
      clientWidth: { value: 1024, configurable: true },
    });
    const body = document.createElement('div');
    Object.defineProperties(body, {
      offsetTop: { value: 64 },
      offsetHeight: { value: 704 },
      scrollHeight: { value: 704 },
      offsetLeft: { value: 0 },
      offsetWidth: { value: 1024 },
      scrollWidth: { value: 1024 },
    });
    container.appendChild(body);

    fireEvent.scroll(window);
    await nextFrame();

    expect(overlayRoot.style.minHeight).toBe('');
    expect(overlayRoot.style.minWidth).toBe('');
    body.remove();
  });

  it('draws a region starting at the tab header row whole, above the sticky controls', async () => {
    const { startPick, annotate } = setup();
    const pick = startPick();
    // The tab header row sits just under the controls bar.
    drag({ x: 114, y: 55 }, { x: 193, y: 107 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);

    expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({
      left: '114px',
      top: '55px',
      width: '79px',
      height: '52px',
    });
    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '193px', top: '55px' });
    const overlayRoot = screen.getByTestId('dashboard-composer-overlay').parentElement!;
    // The sticky dashboard controls are at theme.zIndex.sidemenu in the same stacking context.
    expect(Number(getComputedStyle(overlayRoot).zIndex)).toBeGreaterThan(createTheme().zIndex.sidemenu);
  });

  it('clamps a drag that starts above the overlay to its top, and captures the clamped box', async () => {
    const { session, annotate } = setup();
    contentRect = { ...contentRect, top: 100 };
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickElement(new AbortController().signal);
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 40, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 300 });
    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({ top: '0px', height: '200px' });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 300 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);

    expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({ top: '0px', height: '200px' });
    // A corner pin on the overlay's top edge is kept whole inside it: its tail drops to a pin's height.
    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '350px', top: '28px' });
    expect(session.resolveBox(ref, overlay.parentElement!.getBoundingClientRect())).toEqual({
      left: 150,
      top: 0,
      width: 200,
      height: 200,
    });
  });

  it('switches tabs with the Region tool active instead of starting a drag', async () => {
    const { session } = setup();
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(new AbortController().signal);
    });
    const settled = track(pick);
    // A tab header in the dashboard container: the overlay lets the pointer through to it.
    const tab = document.createElement('button');
    tab.setAttribute('role', 'tab');
    const onTabClick = jest.fn();
    tab.addEventListener('click', onTabClick);
    screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!.appendChild(tab);
    document.elementsFromPoint = () => [tab];

    fireEvent.pointerDown(tab, { clientX: 10, clientY: 10, button: 0 });
    fireEvent.pointerMove(tab, { clientX: 12, clientY: 11 });
    fireEvent.pointerUp(tab, { clientX: 12, clientY: 11 });
    fireEvent.click(tab, { clientX: 12, clientY: 11 });
    await act(async () => {});

    expect(onTabClick).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().pickMode).toBe('region');
    tab.remove();
  });

  it('forgets a region once no annotation references it', async () => {
    const { session, startPick, annotate } = setup();
    const { ref } = await drawRegion(startPick);
    annotate([item({ id: 'r', ref })]);
    expect(session.getAnnotationAnchor('r')).not.toBeNull();

    annotate([]);
    annotate([item({ id: 'r', ref })]);

    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
    expect(session.getAnnotationAnchor('r')).toBeNull();
  });
});

describe('drag selection', () => {
  const drag = (from: { x: number; y: number }, to: { x: number; y: number }, init: { metaKey?: boolean } = {}) => {
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: from.x, clientY: from.y, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: to.x, clientY: to.y });
    fireEvent.pointerUp(overlay, { clientX: to.x, clientY: to.y, ...init });
    fireEvent.click(overlay, { clientX: to.x, clientY: to.y });
  };

  /** The panel inside the dashboard's container, where a drag looks for what it covers. */
  const setupInBody = () => {
    const result = setup();
    mountDashboardBody();
    return result;
  };

  const pickElements = (session: ComposerSession) => {
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickElement(new AbortController().signal, { drag: 'elements' });
    });
    return pick;
  };

  const track = <T,>(promise: Promise<T>) => {
    const settled = jest.fn();
    promise.then(settled);
    return settled;
  };

  it('resolves a Select drag over a panel to that panel, pointed where the drag ended', async () => {
    const { session } = setupInBody();
    const pick = pickElements(session);

    // The panel spans 100..500 x 200..500; the drag ends inside it.
    drag({ x: 50, y: 150 }, { x: 300, y: 350 });

    await expect(pick).resolves.toEqual({
      elements: [
        {
          ref: { kind: 'panel', panelId: 3 },
          label: 'Latency',
          tabPath: [],
          point: { x: 0.5, y: 0.5 },
        },
      ],
      additive: false,
    });
  });

  it('outlines only what it picks: the first 20 elements it covers', async () => {
    const scene = transformSaveModelToScene({
      dashboard: {
        title: 'Many panels',
        uid: 'overlay-test',
        version: 1,
        schemaVersion: 39,
        panels: Array.from({ length: 22 }, (_, index) => ({
          id: index + 1,
          type: 'text',
          title: `Panel ${index + 1}`,
          gridPos: { x: 0, y: index * 8, w: 12, h: 8 },
        })),
        // The built-in layer stays off, as in `setup`: it would query a data source these tests lack.
        annotations: {
          list: [
            {
              builtIn: 1,
              iconColor: 'rgba(0, 211, 255, 1)',
              enable: false,
              hide: true,
              name: 'Annotations & Alerts',
              type: 'dashboard',
              datasource: { uid: '-- Grafana --', type: 'grafana' },
            },
          ],
        },
      },
      meta: { canEdit: true, canSave: true },
    });
    deactivate = scene.activate();
    const session = ComposerSession.enter(scene);
    render(<ComposerOverlay session={session} />);
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    // Every stand-in root measures as the same panel box, so the drag covers all 22.
    for (let id = 1; id <= 22; id++) {
      const root = document.createElement('div');
      root.setAttribute('data-viz-panel-key', `panel-${id}`);
      overlay.parentElement!.parentElement!.appendChild(root);
    }
    const pick = pickElements(session);

    fireEvent.pointerDown(overlay, { clientX: 50, clientY: 150, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 300, clientY: 350 });
    expect(screen.getAllByTestId('composer-drag-covered')).toHaveLength(20);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 350 });

    const { elements } = (await pick) as { elements: Array<{ ref: { panelId: number } }> };
    expect(elements.map((element) => element.ref.panelId)).toEqual(Array.from({ length: 20 }, (_, index) => index + 1));
  });

  it('keeps the point inside the panel when the drag ends past it', async () => {
    const { session } = setupInBody();
    const pick = pickElements(session);

    drag({ x: 150, y: 250 }, { x: 900, y: 700 });

    await expect(pick).resolves.toMatchObject({ elements: [{ point: { x: 1, y: 1 } }] });
  });

  it('outlines the panels a drag covers while it runs, and nothing once it ends', async () => {
    const { session } = setupInBody();
    const pick = pickElements(session);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 20, clientY: 100, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 60, clientY: 150 });
    expect(screen.queryByTestId('composer-drag-covered')).not.toBeInTheDocument();
    fireEvent.pointerMove(overlay, { clientX: 150, clientY: 250 });
    expect(screen.getByTestId('composer-drag-covered')).toHaveStyle({
      left: '100px',
      top: '200px',
      width: '400px',
      height: '300px',
    });
    fireEvent.pointerUp(overlay, { clientX: 150, clientY: 250 });

    await expect(pick).resolves.toMatchObject({ elements: [{ ref: { kind: 'panel', panelId: 3 } }] });
    expect(screen.queryByTestId('composer-drag-covered')).not.toBeInTheDocument();
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
  });

  it('keeps the drag selection outline of a partly visible panel inside the overlay', () => {
    const { session } = setupInBody();
    panelRect = { left: 700, top: 600, width: 400, height: 300 };
    pickElements(session);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 650, clientY: 550, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 800, clientY: 700 });

    expect(screen.getByTestId('composer-drag-covered')).toHaveStyle({ width: '324px', height: '168px' });
  });

  it('leaves the pick pending after a drag that covers no element, and draws no region', async () => {
    const { session } = setupInBody();
    const settled = track(pickElements(session));

    drag({ x: 600, y: 550 }, { x: 900, y: 700 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().picking).toBe(true);
  });

  it('marks a ⌘-drag as additive', async () => {
    const { session } = setupInBody();
    const pick = pickElements(session);

    drag({ x: 50, y: 150 }, { x: 300, y: 350 }, { metaKey: true });

    await expect(pick).resolves.toMatchObject({ additive: true });
  });

  it('still picks a panel on a click', async () => {
    const { session } = setupInBody();
    const pick = pickElements(session);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 200, clientY: 350 });
    fireEvent.click(overlay, { clientX: 200, clientY: 350 });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'panel', panelId: 3 }, point: { x: 0.25, y: 0.5 } });
  });

  it('says a drag selects panels in the hint', async () => {
    const { session } = setupInBody();
    pickElements(session);

    fireEvent.pointerMove(screen.getByTestId('dashboard-composer-overlay'), { clientX: 200, clientY: 350 });
    await nextFrame();

    expect(screen.getByRole('tooltip', { hidden: true })).toHaveTextContent(
      'Click to ask about a panel, or drag to select panels'
    );
  });
});

/** The built-in annotation's control, as DataLayerControl renders it, in the dashboard container. */
function annotationControl(scene: DashboardScene) {
  const layer = sceneGraph.findObject(scene, (obj) => obj instanceof dataLayers.AnnotationsDataLayer)!;
  const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
  const control = document.createElement('div');
  control.setAttribute('data-dashboard-element-key', layer.state.key!);
  control.setAttribute('data-dashboard-element-type', 'annotation');
  const label = document.createElement('label');
  label.textContent = 'Annotations & Alerts';
  const toggle = document.createElement('input');
  toggle.type = 'checkbox';
  control.append(label, toggle);
  container.appendChild(control);
  return { control, label, toggle };
}

describe('the Screenshot tool', () => {
  const track = <T,>(promise: Promise<T>) => {
    const settled = jest.fn();
    promise.then(settled);
    return settled;
  };

  it('draws a region on a drag even when Select drags would pick elements', async () => {
    const { session } = setup();
    act(() => session.setTool('screenshot'));
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickElement(new AbortController().signal, { drag: 'elements' });
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });
    expect(screen.getByTestId('composer-region-draft')).toBeInTheDocument();
    expect(screen.queryByTestId('composer-drag-covered')).not.toBeInTheDocument();
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region' },
      intersects: [{ ref: { kind: 'panel', panelId: 3 }, label: 'Latency' }],
    });
  });

  it('ignores a click on a panel and shows no hover outline', async () => {
    const { session, startPick } = setup();
    act(() => session.setTool('screenshot'));
    const settled = track(startPick());
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerMove(overlay, { clientX: 200, clientY: 350 });
    await nextFrame();
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveTextContent('Drag to capture a region');
    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 200, clientY: 350 });
    fireEvent.click(overlay, { clientX: 200, clientY: 350 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().picking).toBe(true);
  });

  it('picks nothing from a click on an annotation label', async () => {
    const { scene, session, startPick } = setup();
    act(() => session.setTool('screenshot'));
    const settled = track(startPick());
    const { label } = annotationControl(scene);

    fireEvent.click(label, { clientX: 30, clientY: 20 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().picking).toBe(true);
  });
});

describe('region capture', () => {
  const mockRenderNode = jest.mocked(renderNode);
  const mockCropToBlob = jest.mocked(cropToBlob);
  const mockReleaseCanvas = jest.mocked(releaseCanvas);
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only the size is read
  const raster = { width: 2048, height: 1536 } as HTMLCanvasElement;
  const webp = new Blob(['webp'], { type: 'image/webp' });
  const live = () => new AbortController().signal;

  beforeEach(() => {
    mockRenderNode.mockReset().mockResolvedValue(raster);
    mockCropToBlob.mockReset().mockResolvedValue(webp);
    mockReleaseCanvas.mockReset();
  });

  async function drawRegion(session: ComposerSession) {
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(live());
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    return ((await pick) as { ref: { kind: 'region'; regionId: string } }).ref.regionId;
  }

  async function capture(session: ComposerSession, regionId: string) {
    let result: unknown;
    await act(async () => {
      result = await session.captureRegion(regionId, live());
    });
    return result;
  }

  function start(session: ComposerSession, regionId: string) {
    let pending: Promise<unknown> = Promise.resolve();
    act(() => {
      pending = session.captureRegion(regionId, live());
    });
    return pending;
  }

  function deferred<T>() {
    let resolve: (value: T) => void = () => {};
    const promise = new Promise<T>((done) => (resolve = done));
    return { promise, resolve };
  }

  it('renders the dashboard without Composer or the sidebar and crops at the raster scale', async () => {
    const { session } = setup();
    const regionId = await drawRegion(session);
    const sidebar = document.createElement('div');
    sidebar.setAttribute('data-extension-sidebar', '');

    const result = await capture(session, regionId);

    expect(result).toEqual({ status: 'ready', image: webp, width: 400, height: 400, capturedAt: expect.any(String) });
    const overlayRoot = screen.getByTestId('dashboard-composer-overlay').parentElement!;
    const [node, { filter }] = mockRenderNode.mock.calls[0];
    expect(node).toBe(overlayRoot.parentElement);
    expect(filter(overlayRoot)).toBe(false);
    expect(filter(sidebar)).toBe(false);
    expect(filter(panelRoot!)).toBe(true);
    // A 1024px wide dashboard rendered 2048px wide: 2 raster pixels per CSS pixel.
    expect(mockCropToBlob).toHaveBeenCalledWith(
      raster,
      { sx: 300, sy: 500, sw: 400, sh: 400, width: 400, height: 400 },
      'image/webp',
      0.85
    );
    expect(mockReleaseCanvas).toHaveBeenCalledWith(raster);
  });

  it('renders only the smallest element that holds the region', async () => {
    const { session } = setup();
    const regionId = await drawRegion(session);
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    const grid = document.createElement('div');
    container.appendChild(grid);
    grid.appendChild(panelRoot!);

    await capture(session, regionId);

    // The region (150..350 x 250..450) lies inside the panel (100..500 x 200..500).
    expect(mockRenderNode.mock.calls[0][0]).toBe(panelRoot);
    // Crop relative to the panel: a 400px wide panel rendered 2048px wide is 5.12 raster px per CSS px.
    expect(mockCropToBlob).toHaveBeenCalledWith(
      raster,
      { sx: 256, sy: 256, sw: 1024, sh: 1024, width: 1024, height: 1024 },
      'image/webp',
      0.85
    );
  });

  it('captures the same box the outline draws', async () => {
    const { session, annotate } = setup();
    const regionId = await drawRegion(session);
    annotate([item({ id: 'r', ref: { kind: 'region', regionId }, point: { x: 1, y: 0 } })]);
    const outline = screen.getByTestId('composer-annotation-outline-r');

    await capture(session, regionId);

    // The container renders at 2 raster px per CSS px and sits at the viewport origin, like the overlay.
    const { sx, sy, sw, sh } = mockCropToBlob.mock.calls[0][1];
    expect([sx / 2, sy / 2, sw / 2, sh / 2]).toEqual(
      ['left', 'top', 'width', 'height'].map((side) => parseFloat(outline.style.getPropertyValue(side)))
    );
  });

  it('widens the render root until it holds a region that runs past its panels', async () => {
    const { session } = setup();
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    const grid = document.createElement('div');
    container.appendChild(grid);
    grid.appendChild(panelRoot!);
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickRegion(live());
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    // Starts left of the panel (which begins at x=100).
    fireEvent.pointerDown(overlay, { clientX: 50, clientY: 250, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { regionId } = ((await pick) as { ref: { regionId: string } }).ref;

    await capture(session, regionId);

    expect(mockRenderNode.mock.calls[0][0]).toBe(grid);
  });

  it('runs one capture at a time and locks picking and tabs until it settles', async () => {
    const { session } = setup();
    const regionId = await drawRegion(session);
    const render = deferred<HTMLCanvasElement>();
    mockRenderNode.mockReturnValue(render.promise);

    const first = start(session, regionId);
    await expect(session.captureRegion(regionId, live())).resolves.toEqual({ status: 'failed', reason: 'busy' });
    expect(session.getOverlayState().capturing).toBe(true);

    const tab = document.createElement('button');
    tab.setAttribute('role', 'tab');
    const onTabClick = jest.fn();
    tab.addEventListener('click', onTabClick);
    document.elementsFromPoint = () => [screen.getByTestId('dashboard-composer-overlay'), tab];
    fireEvent.click(screen.getByTestId('dashboard-composer-overlay'), { clientX: 10, clientY: 10 });
    expect(onTabClick).not.toHaveBeenCalled();

    await act(async () => {
      render.resolve(raster);
      await first;
    });
    await expect(first).resolves.toMatchObject({ status: 'ready' });
    expect(session.getOverlayState().capturing).toBe(false);
  });

  it('times out after 10 seconds and drops the late result', async () => {
    const { session } = setup();
    const regionId = await drawRegion(session);
    const render = deferred<HTMLCanvasElement>();
    mockRenderNode.mockReturnValue(render.promise);
    jest.useFakeTimers();
    try {
      const pending = start(session, regionId);
      await act(async () => {
        jest.advanceTimersByTime(10_000);
      });
      await expect(pending).resolves.toEqual({ status: 'failed', reason: 'timeout' });

      await act(async () => render.resolve(raster));
      expect(mockCropToBlob).not.toHaveBeenCalled();
      expect(mockReleaseCanvas).toHaveBeenCalledWith(raster);
    } finally {
      jest.useRealTimers();
    }
  });

  it('is not_visible unless the region is fully in view, and when the page scrolls mid-capture', async () => {
    const { session } = setup();
    const body = mountDashboardBody();
    try {
      const regionId = await drawRegion(session);

      body.scrollTop = 300;
      await expect(capture(session, regionId)).resolves.toEqual({ status: 'failed', reason: 'not_visible' });
      expect(mockRenderNode).not.toHaveBeenCalled();

      body.scrollTop = 0;
      mockRenderNode.mockReturnValue(deferred<HTMLCanvasElement>().promise);
      const pending = start(session, regionId);
      await act(async () => {
        fireEvent.scroll(window);
        await pending;
      });
      await expect(pending).resolves.toEqual({ status: 'failed', reason: 'not_visible' });
    } finally {
      body.remove();
    }
  });

  describe('a region drawn from the dashboard controls', () => {
    const drawFromControls = async (to: { x: number; y: number }) => {
      const { session, annotate } = setup();
      const body = mountDashboardBody();
      // The body scrolls below the 64px controls bar, as the sidebar layout renders it.
      bodyRect = { left: 0, top: 64, width: 1024, height: 704 };
      let pick: Promise<unknown> = Promise.resolve();
      act(() => {
        pick = session.pickRegion(live());
      });
      const overlay = screen.getByTestId('dashboard-composer-overlay');
      fireEvent.pointerDown(overlay, { clientX: 20, clientY: 10, button: 0 });
      fireEvent.pointerUp(overlay, { clientX: to.x, clientY: to.y });
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
      const { regionId } = ((await pick) as { ref: { kind: 'region'; regionId: string } }).ref;
      annotate([item({ id: 'r', ref: { kind: 'region', regionId }, point: { x: 1, y: 0 } })]);
      const scrollBody = async (top: number) => {
        body.scrollTop = top;
        fireEvent.scroll(body);
        await nextFrame();
      };
      return { session, body, regionId, scrollBody };
    };

    it('is captured, and stays on the controls while the body scrolls when it lies wholly on them', async () => {
      const { session, body, regionId, scrollBody } = await drawFromControls({ x: 300, y: 50 });
      try {
        await expect(capture(session, regionId)).resolves.toMatchObject({ status: 'ready' });

        await scrollBody(100);

        expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({ left: '20px', top: '10px' });
        await expect(capture(session, regionId)).resolves.toMatchObject({ status: 'ready' });
      } finally {
        body.remove();
      }
    });

    it('is captured, and moves with the body content it covers when it runs into it', async () => {
      const { session, body, regionId, scrollBody } = await drawFromControls({ x: 300, y: 300 });
      try {
        await expect(capture(session, regionId)).resolves.toMatchObject({ status: 'ready' });

        await scrollBody(100);

        expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({ left: '20px', top: '-90px' });
        await expect(capture(session, regionId)).resolves.toEqual({ status: 'failed', reason: 'not_visible' });
      } finally {
        body.remove();
      }
    });
  });

  it("refuses a region over the dashboard's own buttons, and captures one beside them", async () => {
    const { session } = setup();
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    // The time picker, refresh, share and mode buttons, on the right of the controls bar.
    const chrome = document.createElement('div');
    chrome.setAttribute('data-dashboard-actions', '');
    container.appendChild(chrome);
    const draw = async (from: { x: number; y: number }, to: { x: number; y: number }) => {
      let pick: Promise<unknown> = Promise.resolve();
      act(() => {
        pick = session.pickRegion(live());
      });
      const overlay = screen.getByTestId('dashboard-composer-overlay');
      fireEvent.pointerDown(overlay, { clientX: from.x, clientY: from.y, button: 0 });
      fireEvent.pointerUp(overlay, { clientX: to.x, clientY: to.y });
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
      return ((await pick) as { ref: { kind: 'region'; regionId: string } }).ref.regionId;
    };

    const overButtons = await draw({ x: 500, y: 5 }, { x: 700, y: 300 });
    await expect(capture(session, overButtons)).resolves.toEqual({ status: 'failed', reason: 'controls' });
    expect(mockRenderNode).not.toHaveBeenCalled();

    const overVariables = await draw({ x: 10, y: 5 }, { x: 590, y: 300 });
    await expect(capture(session, overVariables)).resolves.toMatchObject({ status: 'ready' });
  });

  it('reports tainted content as unsupported and an oversized dashboard as too_large', async () => {
    const { session } = setup();
    const regionId = await drawRegion(session);

    mockCropToBlob.mockRejectedValue(new DOMException('Tainted canvas', 'SecurityError'));
    await expect(capture(session, regionId)).resolves.toEqual({ status: 'failed', reason: 'unsupported' });

    contentRect = { ...contentRect, height: 20_000 };
    await expect(capture(session, regionId)).resolves.toEqual({ status: 'failed', reason: 'too_large' });
  });

  it('fails for an unknown region or a closed session', async () => {
    const { session } = setup();
    const regionId = await drawRegion(session);
    await expect(session.captureRegion('region-unknown', live())).resolves.toEqual({
      status: 'failed',
      reason: 'failed',
    });
    act(() => {
      session.exit();
    });
    await expect(session.captureRegion(regionId, live())).resolves.toEqual({ status: 'failed', reason: 'failed' });
  });
});

// Composer is a mode, not a layout: the user may dock the extension sidebar next to the page and stay in it.
describe('with the extension sidebar docked', () => {
  let sidebar: HTMLElement | undefined;

  beforeEach(() => {
    jest
      .mocked(renderNode)
      .mockReset()
      .mockResolvedValue(
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only the size is read
        { width: 1400, height: 1536 } as HTMLCanvasElement
      );
    jest
      .mocked(cropToBlob)
      .mockReset()
      .mockResolvedValue(new Blob(['webp'], { type: 'image/webp' }));
    // The docked column beside the page, which narrows from 1024px to 700px.
    sidebar = document.createElement('div');
    sidebar.setAttribute('data-extension-sidebar', '');
    document.body.appendChild(sidebar);
    contentRect = { ...contentRect, width: 700 };
    sidebarRect = { left: 700, top: 0, width: 324, height: 768 };
  });

  afterEach(() => sidebar?.remove());

  it('moves pins with the content when the page narrows, without a scroll or window resize', async () => {
    const callbacks = new Map<Element, () => void>();
    const original = window.ResizeObserver;
    class ManualResizeObserver {
      constructor(private readonly callback: ResizeObserverCallback) {}
      observe(target: Element) {
        callbacks.set(target, () => this.callback([], this));
      }
      unobserve() {}
      disconnect() {}
    }
    window.ResizeObserver = ManualResizeObserver;
    try {
      const { annotate } = setup();
      annotate([item()]);
      expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '200px' });

      // Docking narrows the dashboard container, and the grid lays the panel out narrower.
      panelRect = { ...panelRect, width: 200 };
      const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
      act(() => callbacks.get(container)?.());
      await nextFrame();

      expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '150px' });
    } finally {
      window.ResizeObserver = original;
    }
  });

  it('still picks panels and draws regions', async () => {
    const { session, startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.click(overlay, { clientX: 200, clientY: 350 });
    await expect(pick).resolves.toMatchObject({ ref: { kind: 'panel', panelId: 3 } });

    let region: Promise<unknown> = Promise.resolve();
    act(() => {
      region = session.pickRegion(new AbortController().signal);
    });
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    await expect(region).resolves.toMatchObject({ ref: { kind: 'region' } });
  });

  it('lets a drag run on under the docked column when the content overflows under it', async () => {
    // Content wider than the page: the overlay reaches under the docked column.
    contentRect = { ...contentRect, width: 1024 };
    const { session, startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 500, clientY: 100, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 900, clientY: 300 });

    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    expect(session.resolveBox(ref, overlay.parentElement!.getBoundingClientRect())).toMatchObject({
      left: 500,
      width: 400,
    });
  });

  it('captures a region without the docked sidebar, at the narrower page scale', async () => {
    const { session } = setup();
    let region: Promise<unknown> = Promise.resolve();
    act(() => {
      region = session.pickRegion(new AbortController().signal);
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { regionId } = ((await region) as { ref: { kind: 'region'; regionId: string } }).ref;

    let result: unknown;
    await act(async () => {
      result = await session.captureRegion(regionId, new AbortController().signal);
    });

    expect(result).toMatchObject({ status: 'ready', width: 400, height: 400 });
    const [, { filter }] = jest.mocked(renderNode).mock.calls[0];
    expect(filter(sidebar!)).toBe(false);
    // A 700px wide page rendered 1400px wide: 2 raster pixels per CSS pixel.
    expect(jest.mocked(cropToBlob)).toHaveBeenCalledWith(
      expect.anything(),
      { sx: 300, sy: 500, sw: 400, sh: 400, width: 400, height: 400 },
      'image/webp',
      0.85
    );
  });
});

// The floating Assistant sits above the overlay; it is never part of the document Composer annotates.
describe('with the extension sidebar floating', () => {
  let sidebar: HTMLElement;

  beforeEach(() => {
    sidebar = document.createElement('div');
    sidebar.setAttribute('data-extension-sidebar', '');
    document.body.appendChild(sidebar);
    // The floating panel in the bottom-right corner of a 1024x768 page.
    sidebarRect = { left: 600, top: 500, width: 400, height: 244 };
  });

  afterEach(() => sidebar.remove());

  function settledFlag(pick: Promise<unknown>) {
    const state = { settled: false };
    void pick.then(() => (state.settled = true));
    return state;
  }

  it('never starts a pick or a region from a press inside it', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const state = settledFlag(pick);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 700, clientY: 600, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 200, clientY: 300 });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    fireEvent.pointerUp(overlay, { clientX: 200, clientY: 300 });
    fireEvent.click(overlay, { clientX: 700, clientY: 600 });
    await act(() => Promise.resolve());

    expect(state.settled).toBe(false);
  });

  it('shows no hint or hover while the pointer is over it', async () => {
    const { startPick } = setup();
    startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerMove(overlay, { clientX: 700, clientY: 600 });
    await nextFrame();

    expect(screen.queryByRole('tooltip', { hidden: true })).not.toBeInTheDocument();
  });

  it('lets a drag run on under it to the full rectangle, and captures the document there without it', async () => {
    jest
      .mocked(renderNode)
      .mockReset()
      .mockResolvedValue(
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- only the size is read
        { width: 2048, height: 1536 } as HTMLCanvasElement
      );
    jest
      .mocked(cropToBlob)
      .mockReset()
      .mockResolvedValue(new Blob(['webp'], { type: 'image/webp' }));
    const { session, startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 800, clientY: 700 });
    // The draft reaches under the panel at (600, 500); the panel paints above the overlay.
    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({
      left: '150px',
      top: '250px',
      width: '650px',
      height: '450px',
    });
    fireEvent.pointerUp(overlay, { clientX: 800, clientY: 700 });

    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    expect(session.resolveBox(ref, overlay.parentElement!.getBoundingClientRect())).toEqual({
      left: 150,
      top: 250,
      width: 650,
      height: 450,
    });

    let result: unknown;
    await act(async () => {
      result = await session.captureRegion(ref.regionId, new AbortController().signal);
    });
    expect(result).toMatchObject({ status: 'ready' });
    const [, { filter }] = jest.mocked(renderNode).mock.calls[0];
    // The document under the Assistant is rendered; the Assistant is not.
    expect(filter(sidebar)).toBe(false);
    expect(filter(panelRoot!)).toBe(true);
    expect(jest.mocked(cropToBlob)).toHaveBeenCalledWith(
      expect.anything(),
      { sx: 300, sy: 500, sw: 1300, sh: 900, width: 1300, height: 900 },
      'image/webp',
      0.85
    );
  });
});

// D6: with Select on, pointer moves and the wheel reach the dashboard; presses, clicks and drags are Composer's.
describe('hover pass-through', () => {
  /** A panel root inside the dashboard container, as the grid renders it, with listeners on it. */
  function panelInContainer() {
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    const panel = document.createElement('div');
    panel.setAttribute('data-viz-panel-key', 'panel-3');
    const plot = document.createElement('canvas');
    panel.appendChild(plot);
    container.appendChild(panel);
    document.elementsFromPoint = () => [plot, panel];
    const seen = {
      pointermove: jest.fn(),
      pointerdown: jest.fn(),
      mousedown: jest.fn(),
      click: jest.fn(),
      wheel: jest.fn(),
    };
    for (const [type, listener] of Object.entries(seen)) {
      plot.addEventListener(type, listener);
    }
    return { plot, seen };
  }

  it('lets pointer moves reach the panel, for its tooltip, and outlines it', () => {
    const { startPick } = setup();
    startPick();
    const { plot, seen } = panelInContainer();

    fireEvent.pointerMove(plot, { clientX: 200, clientY: 350 });

    expect(seen.pointermove).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[data-testid="dashboard-composer-overlay"] > div')).toBeInTheDocument();
  });

  it('moves the outline to what scrolls under a still pointer', async () => {
    const { startPick } = setup();
    startPick();
    const { plot } = panelInContainer();
    fireEvent.pointerMove(plot, { clientX: 200, clientY: 350 });
    expect(document.querySelector('[data-testid="dashboard-composer-overlay"] > div')).toBeInTheDocument();

    document.elementsFromPoint = () => [];
    fireEvent.scroll(window);
    await nextFrame();

    expect(document.querySelector('[data-testid="dashboard-composer-overlay"] > div')).not.toBeInTheDocument();
  });

  it('picks the panel on a click, which never reaches the panel', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const { plot, seen } = panelInContainer();

    fireEvent.pointerDown(plot, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerUp(plot, { clientX: 200, clientY: 350 });
    fireEvent.click(plot, { clientX: 200, clientY: 350 });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'panel', panelId: 3 }, additive: false });
    expect(seen.click).not.toHaveBeenCalled();
  });

  it('blocks the press, so neither panel drag nor graph drag-to-zoom starts', () => {
    const { startPick } = setup();
    startPick();
    const { plot, seen } = panelInContainer();

    const pressed = fireEvent.pointerDown(plot, { clientX: 200, clientY: 350, button: 0 });
    const moused = fireEvent.mouseDown(plot, { clientX: 200, clientY: 350, button: 0 });

    // fireEvent returns false when the default was prevented.
    expect(pressed).toBe(false);
    expect(moused).toBe(false);
    expect(seen.pointerdown).not.toHaveBeenCalled();
    expect(seen.mousedown).not.toHaveBeenCalled();
  });

  it('passes presses and clicks to the document while no pick is pending, so it works as outside Composer', () => {
    setup();
    const { plot, seen } = panelInContainer();

    const pressed = fireEvent.pointerDown(plot, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.mouseDown(plot, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.click(plot, { clientX: 200, clientY: 350 });
    fireEvent.pointerMove(plot, { clientX: 210, clientY: 360 });

    expect(pressed).toBe(true);
    expect(seen.pointerdown).toHaveBeenCalledTimes(1);
    expect(seen.mousedown).toHaveBeenCalledTimes(1);
    expect(seen.click).toHaveBeenCalledTimes(1);
    expect(seen.pointermove).toHaveBeenCalledTimes(1);
  });

  it('holds presses again while paused, even with no pick pending', () => {
    const { session } = setup();
    act(() => session.setPaused(true));
    const { plot, seen } = panelInContainer();

    fireEvent.pointerDown(plot, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.click(plot, { clientX: 200, clientY: 350 });

    expect(seen.pointerdown).not.toHaveBeenCalled();
    expect(seen.click).not.toHaveBeenCalled();
  });

  it('lets the wheel scroll', () => {
    const { startPick } = setup();
    startPick();
    const { plot, seen } = panelInContainer();

    const scrolled = fireEvent.wheel(plot, { deltaY: 120 });

    expect(scrolled).toBe(true);
    expect(seen.wheel).toHaveBeenCalledTimes(1);
  });

  it('still turns a press that moves 8px into a region drag', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const { plot } = panelInContainer();

    fireEvent.pointerDown(plot, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(plot, { clientX: 350, clientY: 450 });
    expect(screen.getByTestId('composer-region-draft')).toBeInTheDocument();
    fireEvent.pointerUp(plot, { clientX: 350, clientY: 450 });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'region' }, additive: false });
  });

  it('leaves clicks inside the extension sidebar alone', () => {
    const { startPick } = setup();
    const pick = startPick();
    const settled = jest.fn();
    void pick.then(settled);
    const sidebar = document.createElement('div');
    sidebar.setAttribute('data-extension-sidebar', '');
    const button = document.createElement('button');
    const onClick = jest.fn();
    button.addEventListener('click', onClick);
    sidebar.appendChild(button);
    document.body.appendChild(sidebar);

    const pressed = fireEvent.pointerDown(button, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.click(button, { clientX: 200, clientY: 350 });

    expect(pressed).toBe(true);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    sidebar.remove();
  });
});

// D7: ⌘/Ctrl adds the picked element to the open comment; core reports the modifier on every pick.
describe('the additive modifier', () => {
  it.each([
    ['⌘', { metaKey: true }],
    ['Ctrl', { ctrlKey: true }],
  ])('reports %s on an element pick', async (_, modifier) => {
    const { startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.click(overlay, { clientX: 200, clientY: 350, ...modifier });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'panel', panelId: 3 }, additive: true });
  });

  it('reports it on a region pick, as held when the drag ends', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450, metaKey: true });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'region' }, additive: true });
  });
});

describe('annotations and data layers', () => {
  it('picks an annotation from a click on its label, pointing at its control', async () => {
    const { scene, startPick } = setup();
    const pick = startPick();
    const { label } = annotationControl(scene);

    fireEvent.click(label, { clientX: 30, clientY: 20, ctrlKey: true });

    await expect(pick).resolves.toEqual({
      ref: { kind: 'annotation', name: 'Annotations & Alerts', layerKind: 'annotation' },
      label: 'Annotations & Alerts',
      tabPath: [],
      point: { x: 1, y: 0 },
      additive: true,
    });
  });

  it('outlines an annotation under the pointer and says it can be picked', async () => {
    const { scene, session } = setup();
    act(() => {
      session.pickElement(new AbortController().signal, { drag: 'elements' });
    });
    const { label } = annotationControl(scene);

    fireEvent.pointerMove(label, { clientX: 30, clientY: 20 });
    await nextFrame();

    expect(screen.getByRole('tooltip', { hidden: true })).toHaveTextContent(
      'Click to ask about an annotation, or drag to select'
    );
    // The control measures as the whole content in these tests.
    expect(screen.getByTestId('composer-hover')).toHaveStyle({
      left: '0px',
      top: '0px',
      width: '1024px',
      height: '768px',
    });
  });

  it('picks an annotation a Select drag covers, with the panels', async () => {
    const { scene, session } = setup();
    mountDashboardBody();
    annotationControl(scene);
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickElement(new AbortController().signal, { drag: 'elements' });
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 50, clientY: 150, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 300, clientY: 350 });
    // The panel and the annotation's control (measured over the whole content here) are both outlined.
    expect(screen.getAllByTestId('composer-drag-covered')).toHaveLength(2);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 350 });

    await expect(pick).resolves.toEqual({
      elements: [
        expect.objectContaining({ ref: { kind: 'panel', panelId: 3 } }),
        {
          ref: { kind: 'annotation', name: 'Annotations & Alerts', layerKind: 'annotation' },
          label: 'Annotations & Alerts',
          tabPath: [],
          point: { x: 1, y: 0 },
        },
      ],
      additive: false,
    });
  });

  it('outlines and pins an annotation from its control', () => {
    const { scene, session, annotate } = setup();
    const { control } = annotationControl(scene);
    const ref = { kind: 'annotation', name: 'Annotations & Alerts', layerKind: 'annotation' } as const;

    expect(session.findElementRoot(ref)).toBe(control);
    annotate([item({ id: 'n', ref, point: { x: 1, y: 0 } })]);

    expect(screen.getByTestId('composer-annotation-outline-n')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();
  });

  // D7: one comment can cover several elements; core outlines each, and keeps one pin.
  it('outlines every element one comment covers, skipping one that does not resolve, with one pin', () => {
    const { scene, annotate } = setup();
    annotationControl(scene);
    const annotation = { kind: 'annotation', name: 'Annotations & Alerts', layerKind: 'annotation' } as const;

    annotate([item({ id: 'm', alsoRefs: [{ kind: 'panel', panelId: 99 }, annotation] })]);

    expect(screen.getByTestId('composer-annotation-outline-m')).toBeInTheDocument();
    // Panel 99 does not resolve, so the annotation is the only other outline.
    expect(screen.getByTestId('composer-annotation-outline-m-also-0')).toBeInTheDocument();
    expect(screen.queryByTestId('composer-annotation-outline-m-also-1')).not.toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /^Comment/ })).toHaveLength(1);
  });

  it('outlines the other elements as their kind is outlined while staged', async () => {
    const { scene, session, startPick, annotate } = setup();
    annotationControl(scene);
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const region = ((await pick) as { ref: { kind: 'region'; regionId: string } }).ref;
    const annotation = { kind: 'annotation', name: 'Annotations & Alerts', layerKind: 'annotation' } as const;

    annotate([item({ id: 's', state: 'staged', alsoRefs: [annotation, region] })]);

    // Staged: the panel and the annotation show no outline, the region a faint one, kept while referenced.
    expect(screen.queryByTestId('composer-annotation-outline-s')).not.toBeInTheDocument();
    expect(screen.queryByTestId('composer-annotation-outline-s-also-0')).not.toBeInTheDocument();
    expect(screen.getByTestId('composer-annotation-outline-s-also-1')).toHaveAttribute('data-state', 'staged');
    expect(
      session.resolveBox(region, screen.getByTestId('dashboard-composer-overlay').getBoundingClientRect())
    ).not.toBeNull();
  });

  it('does not pick rows or tabs yet', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const settled = jest.fn();
    void pick.then(settled);
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    const row = document.createElement('div');
    row.setAttribute('data-dashboard-element-key', 'row-1');
    row.setAttribute('data-dashboard-element-type', 'row');
    container.appendChild(row);
    document.elementsFromPoint = () => [row];

    fireEvent.click(row, { clientX: 30, clientY: 20 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
  });
});

/**
 * A stand-in for DashboardControlsChrome around `controls`: it clips its overflow, as the chrome does while it
 * caps and scrolls a long variable list, and it sits from `top` to `bottom`.
 */
function wrapInChrome(controls: HTMLElement, { top = 0, bottom = 64 } = {}) {
  const chrome = document.createElement('div');
  chrome.style.overflowY = 'auto';
  controls.replaceWith(chrome);
  chrome.appendChild(controls);
  const rect = controls.getBoundingClientRect();
  chrome.getBoundingClientRect = () => ({ ...rect, top, bottom, y: top, height: bottom - top });
  return chrome;
}

describe('dashboard controls', () => {
  function mountControls() {
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    const controls = document.createElement('div');
    controls.setAttribute('data-testid', 'data-testid dashboard controls');
    const save = document.createElement('button');
    save.textContent = 'Save';
    controls.appendChild(save);
    container.appendChild(controls);
    return { controls, save };
  }
  const blocker = () => screen.getByTestId('dashboard-composer-overlay');

  it('clips the hover outline where a panel scrolls under the controls', () => {
    const { startPick } = setup();
    mountControls();
    panelRect = { left: 100, top: 20, width: 400, height: 300 };
    startPick();

    fireEvent.pointerMove(blocker(), { clientX: 250, clientY: 100 });

    expect(screen.getByTestId('composer-hover')).toHaveStyle({ clipPath: 'inset(44px -4px -4px)' });
  });

  it('limits a Select drag to the visible controls height when the variable list scrolls', () => {
    const { session } = setup();
    wrapInChrome(mountControls().controls, { bottom: 48 });
    act(() => {
      session.pickElement(new AbortController().signal, { drag: 'elements' });
    });

    fireEvent.pointerDown(blocker(), { clientX: 300, clientY: 60, button: 0 });
    fireEvent.pointerMove(blocker(), { clientX: 100, clientY: 20 });

    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({ clipPath: 'inset(28px -4px -4px)' });
  });

  it('does not take the part of the controls scrolled out of their chrome for the controls', () => {
    const { startPick } = setup();
    startPick();
    const { controls, save } = mountControls();
    // The chrome starts 30px down: the controls above that are scrolled up under the app header.
    wrapInChrome(controls, { top: 30 });
    const header = document.createElement('button');
    document.body.appendChild(header);

    fireEvent.pointerDown(header, { clientX: 100, clientY: 10, button: 0 });
    fireEvent.pointerMove(window, { clientX: 100, clientY: 120 });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    fireEvent.pointerUp(header, { clientX: 100, clientY: 120 });

    fireEvent.pointerDown(save, { clientX: 100, clientY: 40, button: 0 });
    fireEvent.pointerMove(window, { clientX: 100, clientY: 140 });
    expect(screen.getByTestId('composer-region-draft')).toBeInTheDocument();
    header.remove();
  });

  it('measures the controls as they are when their parent does not clip them', () => {
    const { startPick } = setup();
    const { controls } = mountControls();
    // A wrapper without a box of its own, which would cut the controls to nothing if its rect counted.
    const wrapper = document.createElement('div');
    wrapper.style.display = 'contents';
    controls.replaceWith(wrapper);
    wrapper.appendChild(controls);
    const rect = controls.getBoundingClientRect();
    wrapper.getBoundingClientRect = () => ({ ...rect, top: 0, bottom: 0, y: 0, height: 0 });
    panelRect = { left: 100, top: 20, width: 400, height: 300 };
    startPick();

    fireEvent.pointerMove(blocker(), { clientX: 250, clientY: 100 });

    expect(screen.getByTestId('composer-hover')).toHaveStyle({ clipPath: 'inset(44px -4px -4px)' });
  });

  it('keeps the pin of a screenshot dragged up to the controls, held just below them', async () => {
    const { session, startPick, annotate } = setup();
    mountControls();
    act(() => session.setTool('screenshot'));
    const pick = startPick();

    fireEvent.pointerDown(blocker(), { clientX: 500, clientY: 200, button: 0 });
    fireEvent.pointerMove(blocker(), { clientX: 700, clientY: 30 });
    fireEvent.pointerUp(blocker(), { clientX: 700, clientY: 30 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);
    const anchor = session.getAnnotationAnchor('r');
    await nextFrame();

    // The region starts where the controls end, so a pin on its top-right corner would sit on them: its tail is
    // held a pin's height (28px) below them instead, and the open editor's anchor follows the pin.
    expect(screen.getByTestId('composer-annotation-outline-r')).toHaveStyle({ top: '64px', height: '136px' });
    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '700px', top: '92px' });
    expect(anchor).toHaveStyle({ left: '714px', top: '14px' });
  });

  it('draws a screenshot started on the controls over them when the page itself scrolls', async () => {
    const { session, startPick, annotate } = setup();
    // No body scroller beside the overlay: the page scrolls, so the scroller's top is the viewport's.
    const { save } = mountControls();
    act(() => session.setTool('screenshot'));
    const pick = startPick();

    fireEvent.pointerDown(save, { clientX: 100, clientY: 20, button: 0 });
    fireEvent.pointerMove(save, { clientX: 400, clientY: 300 });
    fireEvent.pointerUp(save, { clientX: 400, clientY: 300 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);

    const outline = screen.getByTestId('composer-annotation-outline-r');
    expect(outline).toHaveStyle({ top: '20px', height: '280px' });
    expect(outline.style.clipPath).toBe('');
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();
  });

  it('keeps a drag that runs up over the controls a drag, though only a sliver of it shows below them', () => {
    const { session, startPick } = setup();
    mountControls();
    act(() => session.setTool('screenshot'));
    startPick();

    fireEvent.pointerDown(blocker(), { clientX: 500, clientY: 69, button: 0 });
    fireEvent.pointerMove(blocker(), { clientX: 500, clientY: 20 });

    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({ top: '64px', height: '5px', width: '0px' });
  });

  it.each(['up', 'down'])(
    'keeps the draft and screenshot below the time picker when dragging %s',
    async (direction) => {
      const { session, startPick } = setup();
      const { save } = mountControls();
      save.setAttribute('data-dashboard-actions', '');
      act(() => session.setTool('screenshot'));
      const pick = startPick();
      const top = { clientX: 700, clientY: 30 };
      const bottom = { clientX: 500, clientY: 200 };
      const [from, to] = direction === 'up' ? [bottom, top] : [top, bottom];
      const target = direction === 'up' ? blocker() : save;

      fireEvent.pointerDown(target, { ...from, button: 0 });
      fireEvent.pointerMove(target, to);
      expect(screen.getByTestId('composer-region-draft')).toHaveStyle({ top: '64px', height: '136px' });
      fireEvent.pointerUp(target, to);

      await expect(pick).resolves.toMatchObject({
        ref: { kind: 'region' },
        rect: { x: 500 / 1024, y: 64 / 768, width: 200 / 1024, height: 136 / 768 },
      });
    }
  );

  it('clips a scrolled screenshot and keeps its open editor below the controls', async () => {
    const { session, annotate } = setup();
    mountControls();
    const body = mountDashboardBody();
    bodyRect = { left: 0, top: 64, width: 1024, height: 704 };
    const region = session.createRegionPick({ left: 150, top: 120, width: 300, height: 150 });
    if (!region) {
      throw new Error('Expected a region on the mounted overlay');
    }
    annotate([item({ ref: region.ref, point: region.point })]);
    const anchor = session.getAnnotationAnchor('a');
    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ top: '120px' });

    body.scrollTop = 100;
    fireEvent.scroll(body);
    await nextFrame();

    expect(screen.getByTestId('composer-annotation-outline-a')).toHaveStyle({ clipPath: 'inset(44px -4px -4px)' });
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
    expect(anchor?.parentElement).toHaveStyle({ top: '64px', overflowY: 'clip' });
    expect(anchor).toHaveStyle({ top: '8px', width: '1px', height: '1px' });
  });

  it('clips an outline where its panel scrolls under the controls, and hides a pin that would sit on them', () => {
    const { annotate } = setup();
    mountControls();
    // The controls band ends at 64px; the panel's top 44px are scrolled under it.
    panelRect = { left: 100, top: 20, width: 400, height: 300 };

    annotate([item({ id: 'a', point: { x: 0.25, y: 0.5 } }), item({ id: 'b', label: '2', point: { x: 0.5, y: 0.1 } })]);

    expect(screen.getByTestId('composer-annotation-outline-a')).toHaveStyle({ clipPath: 'inset(44px -4px -4px)' });
    // Pin 1 points below the band; pin 2's point, 30px down the panel, is under it.
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Comment 2' })).not.toBeInTheDocument();
  });

  it('draws nothing for a panel the controls cover, keeping an open editor just below them', async () => {
    const { session, annotate } = setup();
    mountControls();
    panelRect = { left: 100, top: -300, width: 400, height: 340 };
    annotate([item(), item({ id: 'b', label: '2', state: 'staged' })]);
    const open = session.getAnnotationAnchor('a');
    const staged = session.getAnnotationAnchor('b');
    await nextFrame();

    expect(screen.queryByTestId('composer-annotation-outline-a')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Comment/ })).not.toBeInTheDocument();
    // The open editor stays in view, a spacing step below the controls; a staged preview has no pin to show beside.
    expect(open).not.toHaveStyle({ display: 'none' });
    expect(open?.parentElement).toHaveStyle({ top: '64px' });
    expect(open).toHaveStyle({ top: '8px' });
    expect(staged).toHaveStyle({ display: 'none' });
  });

  it('lets the pointer through to the controls band and blocks the body again below it', () => {
    const { startPick } = setup();
    startPick();
    const { save } = mountControls();
    const onSave = jest.fn();
    save.addEventListener('click', onSave);

    fireEvent.pointerMove(window, { clientX: 100, clientY: 30 });
    // Transparent to the pointer, so the real Save, Refresh and time picker receive it.
    expect(blocker()).toHaveStyle({ pointerEvents: 'none' });
    fireEvent.click(save);
    expect(onSave).toHaveBeenCalledTimes(1);

    fireEvent.pointerMove(window, { clientX: 100, clientY: 300 });
    expect(blocker().style.pointerEvents).toBe('');
  });

  it('never starts a pick or a region from a press on the controls', async () => {
    const { startPick } = setup();
    const settled = jest.fn();
    startPick().then(settled);
    mountControls();

    fireEvent.pointerDown(blocker(), { clientX: 100, clientY: 30, button: 0 });
    fireEvent.pointerMove(blocker(), { clientX: 300, clientY: 300 });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    fireEvent.pointerUp(blocker(), { clientX: 300, clientY: 300 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
  });

  it('shows no hint over the controls', () => {
    jest.useFakeTimers();
    try {
      const { startPick } = setup();
      startPick();
      mountControls();
      fireEvent.pointerMove(window, { clientX: 100, clientY: 30 });
      fireEvent.pointerMove(blocker(), { clientX: 100, clientY: 30 });
      act(() => {
        jest.advanceTimersByTime(16);
      });
      expect(screen.queryByRole('tooltip', { hidden: true })).not.toBeInTheDocument();
    } finally {
      jest.useRealTimers();
    }
  });

  it('draws a region from a drag that starts on the controls, and keeps its click from the control', async () => {
    const { startPick } = setup();
    const pick = startPick();
    const { save } = mountControls();
    const onSave = jest.fn();
    save.addEventListener('click', onSave);

    fireEvent.pointerDown(save, { clientX: 100, clientY: 30, button: 0 });
    fireEvent.pointerMove(window, { clientX: 140, clientY: 120 });
    expect(screen.getByTestId('composer-region-draft')).toHaveStyle({
      left: '100px',
      top: '30px',
      width: '40px',
      height: '90px',
    });
    fireEvent.pointerMove(window, { clientX: 400, clientY: 300 });
    fireEvent.pointerUp(save, { clientX: 400, clientY: 300 });
    fireEvent.click(save);

    expect(onSave).not.toHaveBeenCalled();
    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region' },
      rect: { x: 100 / 1024, y: 30 / 768, width: 300 / 1024, height: 270 / 768 },
    });
  });

  it('marks nothing with Remove on a drag from the controls onto a panel, and marks on the next click', async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    act(() => session.setTool('remove'));
    const pick = startPick();
    const settled = jest.fn();
    pick.then(settled);
    const { controls, save } = mountControls();
    // A press and release on different elements click their nearest common ancestor.
    const common = controls.parentElement!;
    expect(common.contains(panelRoot!)).toBe(true);

    fireEvent.pointerDown(save, { clientX: 100, clientY: 30, button: 0 });
    fireEvent.pointerMove(window, { clientX: 200, clientY: 350 });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    fireEvent.pointerUp(panelRoot!, { clientX: 200, clientY: 350 });
    fireEvent.click(common, { clientX: 200, clientY: 350 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
    expect(session.getOverlayState().picking).toBe(true);

    fireEvent.pointerDown(panelRoot!, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerUp(panelRoot!, { clientX: 200, clientY: 350 });
    fireEvent.click(panelRoot!, { clientX: 200, clientY: 350 });

    await expect(pick).resolves.toMatchObject({ ref: { kind: 'panel', panelId: 3 }, tool: 'remove' });
  });

  it('leaves a press on the controls that moves less than 8px to the control', async () => {
    const { startPick } = setup();
    const settled = jest.fn();
    startPick().then(settled);
    const { save } = mountControls();
    const onSave = jest.fn();
    save.addEventListener('click', onSave);

    fireEvent.pointerDown(save, { clientX: 100, clientY: 30, button: 0 });
    fireEvent.pointerMove(window, { clientX: 104, clientY: 33 });
    fireEvent.pointerUp(save, { clientX: 104, clientY: 33 });
    fireEvent.click(save);
    await act(async () => {});

    expect(onSave).toHaveBeenCalledTimes(1);
    expect(settled).not.toHaveBeenCalled();
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
  });

  it('blurs a control the drag started on', () => {
    const { startPick } = setup();
    startPick();
    const { save } = mountControls();
    save.focus();
    expect(save).toHaveFocus();

    fireEvent.pointerDown(save, { clientX: 100, clientY: 30, button: 0 });
    fireEvent.pointerMove(window, { clientX: 200, clientY: 200 });

    expect(save).not.toHaveFocus();
  });

  it('keeps the pin of a region drawn from the controls clickable', async () => {
    const { session, startPick, annotate } = setup();
    mountDashboardBody();
    bodyRect = { left: 0, top: 64, width: 1024, height: 704 };
    const { controls } = mountControls();
    const pick = startPick();
    fireEvent.pointerDown(controls, { clientX: 150, clientY: 40, button: 0 });
    fireEvent.pointerMove(window, { clientX: 350, clientY: 200 });
    fireEvent.pointerUp(window, { clientX: 350, clientY: 200 });
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves a region
    const { ref } = (await pick) as { ref: { kind: 'region'; regionId: string } };
    annotate([item({ id: 'r', ref, point: { x: 1, y: 0 } })]);
    const listener = jest.fn();
    session.onAnnotationClick(listener);

    fireEvent.pointerMove(window, { clientX: 350, clientY: 40 });
    await userEvent.click(screen.getByRole('button', { name: 'Comment 1' }));

    expect(listener).toHaveBeenCalledWith('r');
  });
});

describe('variables', () => {
  function withVariable(scene: DashboardScene) {
    scene.setState({
      $variables: new SceneVariableSet({
        variables: [new CustomVariable({ name: 'env', label: 'Environment', query: 'dev,prod' })],
      }),
    });
  }

  /** A stand-in for the variable's control in the dashboard controls: a label and a value picker. */
  function mountVariableControl(scene: DashboardScene) {
    const container = screen.getByTestId('dashboard-composer-overlay').parentElement!.parentElement!;
    const controls = document.createElement('div');
    controls.setAttribute('data-testid', 'data-testid dashboard controls');
    const control = document.createElement('div');
    control.setAttribute('data-dashboard-element-type', 'variable');
    control.setAttribute('data-dashboard-element-key', sceneGraph.lookupVariable('env', scene)!.state.key!);
    const label = document.createElement('label');
    label.textContent = 'Environment';
    const value = document.createElement('button');
    value.textContent = 'dev';
    control.append(label, value);
    controls.appendChild(control);
    container.appendChild(controls);
    return { label, value };
  }

  it('picks a variable from a click on its label', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    const pick = startPick();
    const { label } = mountVariableControl(scene!);

    const clicked = fireEvent.click(label);

    expect(clicked).toBe(false); // the label does not go on to focus the value picker
    await expect(pick).resolves.toEqual({
      ref: { kind: 'variable', name: 'env' },
      additive: false,
      label: 'Environment',
      tabPath: [],
      point: { x: 1, y: 0 },
    });
  });

  it('picks a variable from a click on its value, like a panel, without opening the value picker', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    const pick = startPick();
    const { value } = mountVariableControl(scene!);
    const onOpen = jest.fn();
    value.addEventListener('mousedown', onOpen);
    value.addEventListener('click', onOpen);

    fireEvent.pointerDown(value, { clientX: 150, clientY: 30, button: 0 });
    fireEvent.mouseDown(value);
    fireEvent.pointerUp(value, { clientX: 150, clientY: 30 });
    fireEvent.click(value);

    expect(onOpen).not.toHaveBeenCalled();
    await expect(pick).resolves.toMatchObject({ ref: { kind: 'variable', name: 'env' }, label: 'Environment' });
  });

  it('draws a region from a drag that starts on a variable, and keeps its click from picking it', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    const pick = startPick();
    const { value } = mountVariableControl(scene!);

    fireEvent.pointerDown(value, { clientX: 150, clientY: 30, button: 0 });
    fireEvent.pointerMove(window, { clientX: 400, clientY: 300 });
    fireEvent.pointerUp(value, { clientX: 400, clientY: 300 });
    fireEvent.click(value);

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region' },
      rect: { x: 150 / 1024, y: 30 / 768, width: 250 / 1024, height: 270 / 768 },
    });
  });

  it('outlines a variable under the pointer, as it does a panel', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    startPick();
    const { value } = mountVariableControl(scene!);

    fireEvent.pointerMove(value, { clientX: 150, clientY: 30 });
    await nextFrame();

    // Nothing else is drawn yet: the only box on the drawn layer is the hover outline.
    expect(screen.getByTestId('dashboard-composer-overlay').children).toHaveLength(1);
    expect(screen.getByTestId('dashboard-composer-overlay').firstElementChild).toHaveStyle({
      left: '20px',
      top: '10px',
      width: '200px',
      height: '40px',
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toHaveTextContent(
      'Click to ask about a variable, or drag to draw a region'
    );
  });

  it('leaves the value picker working with the Region tool', async () => {
    let scene: DashboardScene | undefined;
    const { session } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    act(() => {
      session.pickRegion(new AbortController().signal);
    });
    const { value } = mountVariableControl(scene!);
    const onOpen = jest.fn();
    value.addEventListener('click', onOpen);

    fireEvent.click(value);

    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it('lists variables a region covers among its intersects', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    const pick = startPick();
    const { label } = mountVariableControl(scene!);

    fireEvent.pointerDown(label, { clientX: 15, clientY: 5, button: 0 });
    fireEvent.pointerMove(window, { clientX: 300, clientY: 300 });
    fireEvent.pointerUp(label, { clientX: 300, clientY: 300 });

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region' },
      intersects: [
        { ref: { kind: 'panel', panelId: 3 }, label: 'Latency' },
        { ref: { kind: 'variable', name: 'env' }, label: 'Environment' },
      ],
    });
  });

  it('outlines a variable and pins it on its top-right corner', () => {
    let scene: DashboardScene | undefined;
    const { annotate } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    mountVariableControl(scene!);

    annotate([item({ id: 'v', ref: { kind: 'variable', name: 'env' }, point: { x: 1, y: 0 } })]);

    expect(screen.getByTestId('composer-annotation-outline-v')).toHaveStyle({
      left: '20px',
      top: '10px',
      width: '200px',
      height: '40px',
    });
    // Tail on the top-right corner (220, 10), held a pin's height inside the overlay's top edge.
    expect(screen.getByRole('button', { name: 'Comment 1' })).toHaveStyle({ left: '220px', top: '28px' });
  });

  it('clips a variable the controls show half of, and draws nothing once they scroll it out of sight', async () => {
    let scene: DashboardScene | undefined;
    const { annotate } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    const control = mountVariableControl(scene!).label.parentElement!;
    // The capped chrome shows the controls down to 48px: the variable, from 10px to 50px, is cut off below.
    wrapInChrome(control.parentElement!, { bottom: 48 });
    annotate([item({ id: 'v', ref: { kind: 'variable', name: 'env' }, point: { x: 1, y: 0 } })]);

    expect(screen.getByTestId('composer-annotation-outline-v')).toHaveStyle({ clipPath: 'inset(-4px -4px 2px -4px)' });
    expect(screen.getByRole('button', { name: 'Comment 1' })).toBeInTheDocument();

    // Scrolled on, it lies below the visible controls, over the dashboard body.
    const rect = control.getBoundingClientRect();
    control.getBoundingClientRect = () => ({ ...rect, top: 100, bottom: 140, y: 100 });
    fireEvent.scroll(window);
    await nextFrame();

    expect(screen.queryByTestId('composer-annotation-outline-v')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
  });

  it("hides a variable's pin once the controls scroll its top-right corner out of sight, while the rest shows", () => {
    let scene: DashboardScene | undefined;
    const { annotate } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    const control = mountVariableControl(scene!).label.parentElement!;
    // The controls have scrolled inside their chrome, which shows them from 20px: the variable, from 10px to 50px,
    // is cut off above, where its pin's point is.
    wrapInChrome(control.parentElement!, { top: 20 });
    annotate([item({ id: 'v', ref: { kind: 'variable', name: 'env' }, point: { x: 1, y: 0 } })]);

    expect(screen.getByTestId('composer-annotation-outline-v')).toHaveStyle({ clipPath: 'inset(10px -4px -4px -4px)' });
    expect(screen.queryByRole('button', { name: 'Comment 1' })).not.toBeInTheDocument();
  });

  it.each([
    { where: 'in view', top: 10, kinds: ['panel', 'variable'] },
    { where: 'scrolled out of sight', top: 100, kinds: ['panel'] },
  ])('picks what a Select drag covers with a variable $where in the controls', async ({ top, kinds }) => {
    let scene: DashboardScene | undefined;
    const { session } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    mountDashboardBody();
    const control = mountVariableControl(scene!).label.parentElement!;
    wrapInChrome(control.parentElement!, { bottom: 48 });
    const rect = control.getBoundingClientRect();
    control.getBoundingClientRect = () => ({ ...rect, top, bottom: top + 40, y: top });
    let pick: Promise<unknown> = Promise.resolve();
    act(() => {
      pick = session.pickElement(new AbortController().signal, { drag: 'elements' });
    });
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    // From the body up over the controls, so the drag reaches the variable's box wherever it has scrolled to.
    fireEvent.pointerDown(overlay, { clientX: 300, clientY: 350, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 10, clientY: 20 });
    expect(screen.getAllByTestId('composer-drag-covered')).toHaveLength(kinds.length);
    fireEvent.pointerUp(overlay, { clientX: 10, clientY: 20 });

    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- the drag above resolves elements
    const { elements } = (await pick) as { elements: Array<{ ref: { kind: string } }> };
    expect(elements.map(({ ref }) => ref.kind).sort()).toEqual(kinds);
  });

  it('moves the outline to the variable under a still pointer when the controls scroll', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    startPick();
    const { value } = mountVariableControl(scene!);
    const control = value.parentElement!;
    document.elementsFromPoint = () => [value];
    fireEvent.pointerMove(value, { clientX: 50, clientY: 30 });
    expect(screen.getByTestId('composer-hover')).toHaveStyle({ top: '10px' });

    // The controls scroll: the variable moves up under the pointer, which has not moved.
    const rect = control.getBoundingClientRect();
    control.getBoundingClientRect = () => ({ ...rect, top: 2, bottom: 42, y: 2 });
    fireEvent.scroll(control.parentElement!);
    await nextFrame();
    expect(screen.getByTestId('composer-hover')).toHaveStyle({ top: '2px' });

    // Scrolled on, nothing in the controls is under it: the dashboard behind them is not what it points at.
    document.elementsFromPoint = () => [];
    fireEvent.scroll(control.parentElement!);
    await nextFrame();
    expect(screen.queryByTestId('composer-hover')).not.toBeInTheDocument();
  });

  it('outlines no variable that something else covers under a still pointer when the controls scroll', async () => {
    let scene: DashboardScene | undefined;
    const { startPick } = setup((s) => {
      withVariable(s);
      scene = s;
    });
    startPick();
    const { value } = mountVariableControl(scene!);
    const control = value.parentElement!;
    document.elementsFromPoint = () => [value];
    fireEvent.pointerMove(value, { clientX: 50, clientY: 30 });
    expect(screen.getByTestId('composer-hover')).toBeInTheDocument();

    // The controls scroll a menu, a pin or another control over the variable: a move there would hit that, not the
    // variable, so the scroll does not outline the variable either.
    const cover = document.createElement('div');
    control.parentElement!.appendChild(cover);
    document.elementsFromPoint = () => [cover, value];
    fireEvent.scroll(control.parentElement!);
    await nextFrame();
    expect(screen.queryByTestId('composer-hover')).not.toBeInTheDocument();
  });
});

describe('pick hint', () => {
  beforeEach(() => jest.useFakeTimers());
  afterEach(() => jest.useRealTimers());

  const PANEL_HINT = 'Click to ask about a panel, or drag to draw a region';
  const EMPTY_HINT = 'Drag to draw a region';
  const hint = () => screen.queryByRole('tooltip', { hidden: true });
  const frame = () =>
    act(() => {
      jest.advanceTimersByTime(16);
    });
  const move = (x: number, y: number) =>
    fireEvent.pointerMove(screen.getByTestId('dashboard-composer-overlay'), { clientX: x, clientY: y });

  it('follows the pointer, one position write per animation frame', () => {
    const { startPick } = setup();
    startPick();

    move(200, 350);
    move(210, 360);
    expect(hint()).not.toBeInTheDocument();
    frame();
    expect(hint()).toHaveTextContent(PANEL_HINT);
    // Only the last move of the frame is applied: 12px down-right of (210, 360).
    expect(hint()!.style.transform).toBe('translate(222px, 372px)');

    move(300, 400);
    expect(hint()!.style.transform).toBe('translate(222px, 372px)');
    frame();
    expect(hint()!.style.transform).toBe('translate(312px, 412px)');
  });

  it('says only how to draw over empty space', () => {
    const { startPick } = setup();
    startPick();
    document.elementsFromPoint = () => [screen.getByTestId('dashboard-composer-overlay')];

    move(900, 300);
    frame();

    expect(hint()).toHaveTextContent(EMPTY_HINT);
  });

  it('flips left and up near the right and bottom edges of the viewport', () => {
    const { startPick } = setup();
    startPick();
    document.elementsFromPoint = () => [screen.getByTestId('dashboard-composer-overlay')];

    move(950, 750);
    frame();

    // A 200x24 hint left of and above the pointer: 950 - 12 - 200 and 750 - 12 - 24.
    expect(hint()!.style.transform).toBe('translate(738px, 714px)');
  });

  it('flips at the overlay edge when it is narrower than the viewport', () => {
    const { startPick } = setup();
    contentRect = { left: 0, top: 0, width: 800, height: 768 };
    startPick();
    document.elementsFromPoint = () => [screen.getByTestId('dashboard-composer-overlay')];

    move(700, 300);
    frame();

    expect(hint()!.style.transform).toBe('translate(488px, 312px)');
  });

  it('clamps the flipped hint to the overlay’s left and top edges when neither side has room', () => {
    const { startPick } = setup();
    contentRect = { left: 100, top: 200, width: 300, height: 60 };
    startPick();

    // The 200x24 hint plus its 12px offset cannot fit on either side of the centre.
    move(250, 230);
    frame();

    expect(hint()!.style.transform).toBe('translate(0px, 0px)');
  });

  it('hides while dragging and when the pointer leaves the dashboard, then comes back', () => {
    const { startPick } = setup();
    startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    move(200, 350);
    frame();
    expect(hint()).toBeInTheDocument();

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    move(260, 420);
    frame();
    expect(hint()).not.toBeInTheDocument();
    fireEvent.pointerCancel(overlay);

    move(205, 355);
    frame();
    expect(hint()).toBeInTheDocument();

    // Off the dashboard, such as onto a pin or into a portalled menu.
    fireEvent.pointerMove(document.body, { clientX: 210, clientY: 360 });
    expect(hint()).not.toBeInTheDocument();
    move(210, 360);
    frame();
    expect(hint()).toBeInTheDocument();
  });

  it('hides when a turn starts, though the pointer has not moved', () => {
    const { session, startPick } = setup();
    startPick();
    move(200, 350);
    frame();
    expect(hint()).toBeInTheDocument();

    act(() => session.setWorking(true));

    expect(hint()).not.toBeInTheDocument();
  });

  it('does not show without a pending pick or during a capture', () => {
    const { session, startPick } = setup();
    move(200, 350);
    frame();
    expect(hint()).not.toBeInTheDocument();

    startPick();
    jest.spyOn(session, 'getOverlayState').mockReturnValue({ ...session.getOverlayState(), capturing: true });
    act(() => session.highlight(null));
    move(200, 350);
    frame();
    expect(hint()).not.toBeInTheDocument();
  });

  it('keeps showing for later picks', async () => {
    const { startPick } = setup();
    const pick = startPick();
    fireEvent.click(screen.getByTestId('dashboard-composer-overlay'), { clientX: 200, clientY: 350 });
    await act(async () => {
      await pick;
    });

    startPick();
    move(200, 350);
    frame();
    expect(hint()).toHaveTextContent(PANEL_HINT);
  });
});

describe('tools', () => {
  const track = <T,>(promise: Promise<T>) => {
    const settled = jest.fn();
    promise.then(settled);
    return settled;
  };

  it('starts on Select, offers Select, Screenshot, Text and Remove, and reports tool changes until unsubscribed', () => {
    const { session } = setup();
    const listener = jest.fn();
    const stop = session.onToolChange(listener);

    expect(session.tools).toEqual(['select', 'screenshot', 'text', 'remove']);
    expect(session.tool).toBe('select');
    act(() => session.setTool('remove'));
    act(() => session.setTool('remove'));
    stop();
    act(() => session.setTool('text'));

    expect(session.tool).toBe('text');
    expect(listener).toHaveBeenCalledTimes(1);
    expect(listener).toHaveBeenCalledWith('remove');
  });

  it('marks a click with Remove for removal, and neither draws nor marks anything on a drag', async () => {
    const { session, startPick } = setup();
    act(() => session.setTool('remove'));
    const pick = startPick();
    const settled = track(pick);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 150, clientY: 250, button: 0 });
    fireEvent.pointerMove(overlay, { clientX: 350, clientY: 450 });
    expect(screen.queryByTestId('composer-region-draft')).not.toBeInTheDocument();
    fireEvent.pointerUp(overlay, { clientX: 350, clientY: 450 });
    // The click the browser fires after the drag, over the panel: swallowed, not a removal.
    fireEvent.click(overlay, { clientX: 350, clientY: 450 });
    await act(async () => {});
    expect(settled).not.toHaveBeenCalled();

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerUp(overlay, { clientX: 200, clientY: 350 });
    fireEvent.click(overlay, { clientX: 200, clientY: 350 });
    await expect(pick).resolves.toEqual({
      ref: { kind: 'panel', panelId: 3 },
      additive: false,
      label: 'Latency',
      tabPath: [],
      point: { x: 0.25, y: 0.5 },
      tool: 'remove',
    });
  });

  it('picks the text selected inside a panel with Text, and never picks on a plain click', async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    const content = panelRoot!.firstElementChild!;
    content.textContent = '12:02 checkout-api retry 3/3 exhausted';
    act(() => session.setTool('text'));
    const pick = startPick();
    const settled = track(pick);
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.click(overlay, { clientX: 200, clientY: 350 });
    await act(async () => {});
    expect(settled).not.toHaveBeenCalled();

    const down = fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    expect(down).toBe(true); // the browser's selection still starts
    const text = content.firstChild!;
    const range = document.createRange();
    range.setStart(text, 6);
    range.setEnd(text, 28);
    window.getSelection()!.removeAllRanges();
    window.getSelection()!.addRange(range);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 350 });

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'panel', panelId: 3 },
      label: 'Latency',
      tool: 'text',
      text: { quote: 'checkout-api retry 3/3', prefix: '12:02', suffix: 'exhausted', rects: [] },
    });
    expect(window.getSelection()!.isCollapsed).toBe(true);
  });

  it('quotes text as drawn: table cells apart, hidden text left out', async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    const content = panelRoot!.firstElementChild!;
    content.innerHTML =
      '<table><tbody>' +
      '<tr><td>service</td><td>errors</td></tr>' +
      '<tr><td>checkout-api</td><td>500<span style="display: none">hidden total</span></td></tr>' +
      '<tr><td>cart</td><td><span style="visibility: hidden">secret</span>12</td></tr>' +
      '</tbody></table>';
    act(() => session.setTool('text'));
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    const cells = content.querySelectorAll('td');

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    const range = document.createRange();
    range.setStart(cells[2].firstChild!, 0);
    range.setEnd(cells[3], cells[3].childNodes.length);
    window.getSelection()!.removeAllRanges();
    window.getSelection()!.addRange(range);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 350 });

    await expect(pick).resolves.toMatchObject({
      tool: 'text',
      text: { quote: 'checkout-api 500', prefix: 'service errors', suffix: 'cart 12' },
    });
  });

  it("starts a cut quote's suffix where the quote stops", async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    const content = panelRoot!.firstElementChild!;
    const words = Array.from({ length: 120 }, (_, index) => `w${String(index).padStart(3, '0')}`);
    content.textContent = words.join(' ');
    act(() => session.setTool('text'));
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    window.getSelection()!.selectAllChildren(content);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 350 });

    const all = words.join(' ');
    const { text } = (await pick) as { text: { quote: string; suffix?: string } };
    expect(text.quote).toBe(all.slice(0, 500).trim());
    expect(text.suffix).toBe(all.slice(500, 540).trim());
    expect(`${text.quote} ${text.suffix}`).toBe(all.slice(0, 540).trim());
  });

  it("pins a Text pick at its last line's bottom-right, so a title's pin stays inside the panel", async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    const content = panelRoot!.firstElementChild!;
    content.textContent = 'Latency';
    // jsdom lays out no text: one line box at the panel's top, 10px in, 20px tall.
    const line = { left: 110, top: 200, right: 300, bottom: 220, width: 190, height: 20 };
    Object.defineProperty(Range.prototype, 'getClientRects', { configurable: true, value: () => [line] });
    act(() => session.setTool('text'));
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 120, clientY: 210, button: 0 });
    window.getSelection()!.selectAllChildren(content);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 210 });

    await expect(pick).resolves.toMatchObject({
      tool: 'text',
      text: { quote: 'Latency', rects: [{ x: 10 / 400, y: 0, width: 190 / 400, height: 20 / 300 }] },
      // (300 - 100) / 400 across, (220 - 200) / 300 down: the line's bottom, not its top.
      point: { x: 0.5, y: 20 / 300 },
    });
    // @ts-expect-error -- jsdom has no getClientRects on Range; remove the stand-in.
    delete Range.prototype.getClientRects;
  });

  it('highlights only the lines of selected text, at most 20, and pins the last one kept', async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    panelRect = { left: 100, top: 200, width: 400, height: 600 };
    const content = panelRoot!.firstElementChild!;
    // 25 cells, one text line each 20px apart; the first two words share a line and are merged.
    content.innerHTML =
      '<div><b>GET</b> <i>/api</i></div>' +
      Array.from({ length: 24 }, (_, index) => `<div class="cell">row ${index}</div>`).join('');
    const lineOf = new Map<Node, { left: number; top: number; width: number; height: number }>();
    const [get, space, api] = Array.from(content.firstElementChild!.childNodes).map((node) => node.firstChild ?? node);
    lineOf.set(get, { left: 110, top: 200, width: 30, height: 20 });
    lineOf.set(space, { left: 140, top: 200, width: 5, height: 20 });
    lineOf.set(api, { left: 145, top: 200, width: 40, height: 20 });
    content.querySelectorAll('.cell').forEach((cell, index) => {
      lineOf.set(cell.firstChild!, { left: 110, top: 220 + index * 20, width: 60 + index, height: 20 });
    });
    const toRect = ({ left, top, width, height }: { left: number; top: number; width: number; height: number }) =>
      ({ left, top, width, height, right: left + width, bottom: top + height }) as DOMRect;
    Object.defineProperty(Range.prototype, 'getClientRects', {
      configurable: true,
      value(this: Range) {
        // A range over elements also reports each cell's whole box, as browsers do.
        const line = lineOf.get(this.startContainer);
        return line ? [toRect(line)] : [toRect({ left: 100, top: 200, width: 400, height: 600 })];
      },
    });
    act(() => session.setTool('text'));
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 120, clientY: 210, button: 0 });
    window.getSelection()!.selectAllChildren(content);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 700 });

    const { text, point } = (await pick) as { text: { rects: unknown[] }; point: { x: number; y: number } };
    expect(text.rects).toHaveLength(20);
    expect(text.rects[0]).toEqual({ x: 10 / 400, y: 0, width: 75 / 400, height: 20 / 600 });
    expect(text.rects[19]).toEqual({ x: 10 / 400, y: 380 / 600, width: 78 / 400, height: 20 / 600 });
    // The last kept line, row 18, ends 188px across and 600px down the viewport, not row 23's.
    expect(point).toEqual({ x: 88 / 400, y: 400 / 600 });
    // @ts-expect-error -- jsdom has no getClientRects on Range; remove the stand-in.
    delete Range.prototype.getClientRects;
  });

  it('draws a Text pick made in a repeat on that repeat, not on the source panel', async () => {
    const { session, startPick, annotate } = setup((scene) => {
      const source = sceneGraph.findByKey(scene, 'panel-3');
      if (!(source instanceof VizPanel) || !(source.parent instanceof DashboardGridItem)) {
        throw new Error('expected the panel in a grid item');
      }
      const clone = source.clone({ key: getCloneKey('panel-3', 1), repeatSourceKey: 'panel-3' });
      source.parent.setState({ repeatedPanels: [clone] });
    });
    const body = mountDashboardBody();
    const cloneRoot = document.createElement('div');
    cloneRoot.setAttribute('data-viz-panel-key', 'panel-3-clone-1');
    cloneRoot.textContent = 'checkout-api 500';
    cloneRoot.getBoundingClientRect = () =>
      ({ left: 600, top: 200, width: 400, height: 300, right: 1000, bottom: 500 }) as DOMRect;
    body.appendChild(cloneRoot);
    const line = { left: 610, top: 200, width: 100, height: 20, right: 710, bottom: 220 };
    Object.defineProperty(Range.prototype, 'getClientRects', { configurable: true, value: () => [line] });
    act(() => session.setTool('text'));
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');

    fireEvent.pointerDown(overlay, { clientX: 620, clientY: 210, button: 0 });
    window.getSelection()!.selectAllChildren(cloneRoot);
    fireEvent.pointerUp(overlay, { clientX: 700, clientY: 210 });
    const picked = (await pick) as {
      point: { x: number; y: number };
      text: { rects: ComposerAnnotation['textRects'] };
    };
    expect(picked).toMatchObject({ ref: { kind: 'panel', panelId: 3 }, text: { quote: 'checkout-api 500' } });

    // What the plugin draws from the pick: the source panel's ref, the pick's point and rects.
    annotate([item({ point: picked.point, textRects: picked.text.rects })]);
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-text-a-0')).toHaveStyle({ left: '610px', top: '200px' });
    expect(screen.getByTestId('composer-annotation-pin-a')).toHaveStyle({ left: '710px', top: '220px' });

    // Once the repeat is gone, the pin falls back to the source panel and the highlight is dropped.
    cloneRoot.remove();
    annotate([item({ point: picked.point, textRects: picked.text.rects, state: 'staged' })]);
    await nextFrame();
    expect(screen.queryByTestId('composer-annotation-text-a-0')).not.toBeInTheDocument();
    expect(screen.getByTestId('composer-annotation-pin-a')).toHaveStyle({ left: '210px' });
    // @ts-expect-error -- jsdom has no getClientRects on Range; remove the stand-in.
    delete Range.prototype.getClientRects;
  });

  it('draws a pick in an expanded repeat on that repeat, and a Text pick there on it once back on the dashboard', async () => {
    const { scene, session, startPick, annotate } = setup((scene) => {
      addLatencyRepeat(scene);
      scene.setState({ viewPanel: 'web-2$panel-3' });
    });
    const body = mountDashboardBody();
    // Panel view renders the expanded repeat alone, not its source.
    panelRoot!.remove();
    const cloneRoot = createRepeatRoot();
    body.appendChild(cloneRoot);

    expect(session.resolveElementPick('panel-3-clone-1', { x: 0.25, y: 0.5 })).toMatchObject({
      ref: { kind: 'panel', panelId: 3 },
    });
    annotate([item()]);
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-pin-a')).toHaveStyle({ left: '700px', top: '350px' });

    const line = { left: 610, top: 200, width: 100, height: 20, right: 710, bottom: 220 };
    Object.defineProperty(Range.prototype, 'getClientRects', { configurable: true, value: () => [line] });
    act(() => session.setTool('text'));
    const pick = startPick();
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 620, clientY: 210, button: 0 });
    window.getSelection()!.selectAllChildren(cloneRoot);
    fireEvent.pointerUp(overlay, { clientX: 700, clientY: 210 });
    const picked = (await pick) as {
      point: { x: number; y: number };
      text: { rects: ComposerAnnotation['textRects'] };
    };

    // Back on the dashboard the source is rendered again, and the text stays on the repeat it came from.
    act(() => scene.setState({ viewPanel: undefined }));
    body.insertBefore(panelRoot!, cloneRoot);
    annotate([item({ id: 'b', point: picked.point, textRects: picked.text.rects })]);
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-text-b-0')).toHaveStyle({ left: '610px', top: '200px' });
    // @ts-expect-error -- jsdom has no getClientRects on Range; remove the stand-in.
    delete Range.prototype.getClientRects;
  });

  it('lists an expanded repeat among the panels a region drawn over it covers', async () => {
    const { startPick } = setup((scene) => {
      addLatencyRepeat(scene);
      scene.setState({ viewPanel: 'web-2$panel-3' });
    });
    const body = mountDashboardBody();
    panelRoot!.remove();
    body.appendChild(createRepeatRoot());
    const pick = startPick();

    const overlay = screen.getByTestId('dashboard-composer-overlay');
    fireEvent.pointerDown(overlay, { clientX: 650, clientY: 250, button: 0, shiftKey: true });
    fireEvent.pointerMove(overlay, { clientX: 750, clientY: 350 });
    fireEvent.pointerUp(overlay, { clientX: 750, clientY: 350 });
    fireEvent.click(overlay, { clientX: 750, clientY: 350 });

    await expect(pick).resolves.toMatchObject({
      ref: { kind: 'region' },
      intersects: [{ ref: { kind: 'panel', panelId: 3 }, label: 'Latency' }],
    });
  });

  it('moves a Text pick made in a repeat onto that repeat once it mounts, after its source', async () => {
    const { session, annotate } = setup(addLatencyRepeat);
    const body = mountDashboardBody();
    // Narrower than its source, so the text must be measured on the repeat, not on the source standing in for it.
    const repeatRoot = createRepeatRoot({ width: 200 });
    body.appendChild(repeatRoot);
    const point = { x: 0.3, y: 0.05 };
    const rects = [{ x: 0.05, y: 0, width: 0.5, height: 0.1 }];
    session.resolveTextPick('panel-3-clone-1', point, { quote: 'checkout-api', rects });
    // As when going back from panel view: the source mounts first, and the repeat a few frames later.
    repeatRoot.remove();
    annotate([item({ point, textRects: rects })]);
    await nextFrame();
    expect(screen.queryByTestId('composer-annotation-text-a-0')).not.toBeInTheDocument();

    body.appendChild(repeatRoot);
    await nextFrame();
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-text-a-0')).toHaveStyle({ left: '610px', top: '200px' });
  });

  it('draws a pin once its panel mounts, frames after the change that shows it', async () => {
    const { annotate } = setup();
    // As when going back from panel view: the dashboard's panels mount lazily, with no scroll or resize after.
    panelRoot!.remove();
    annotate([item({ state: 'staged' })]);
    await nextFrame();
    expect(screen.queryByTestId('composer-annotation-pin-a')).not.toBeInTheDocument();

    document.body.appendChild(panelRoot!);
    await nextFrame();
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-pin-a')).toBeInTheDocument();
  });

  it("keeps a Text highlight while the dashboard scrolls, and drops it, keeping the pin, once the panel's content scrolls", async () => {
    const { annotate } = setup();
    const body = mountDashboardBody();
    const rows = panelRoot!.firstElementChild!;
    annotate([item({ textRects: [{ x: 0.1, y: 0.5, width: 0.5, height: 0.1 }] })]);
    await nextFrame();

    panelRect = { ...panelRect, top: 100 };
    fireEvent.scroll(body);
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-text-a-0')).toHaveStyle({ top: '250px' });

    fireEvent.scroll(rows);
    await nextFrame();
    expect(screen.queryByTestId('composer-annotation-text-a-0')).not.toBeInTheDocument();
    expect(screen.getByTestId('composer-annotation-pin-a')).toBeInTheDocument();
  });

  it('drops a Text highlight once its panel resizes, since its text has reflowed', async () => {
    const { annotate } = setup();
    annotate([item({ textRects: [{ x: 0.1, y: 0.5, width: 0.5, height: 0.1 }] })]);
    await nextFrame();
    expect(screen.getByTestId('composer-annotation-text-a-0')).toBeInTheDocument();

    panelRect = { ...panelRect, width: 300 };
    fireEvent(window, new Event('resize'));
    await nextFrame();
    expect(screen.queryByTestId('composer-annotation-text-a-0')).not.toBeInTheDocument();
    expect(screen.getByTestId('composer-annotation-pin-a')).toBeInTheDocument();
  });

  it('ignores a Text selection outside every element', async () => {
    const { session, startPick } = setup();
    mountDashboardBody();
    act(() => session.setTool('text'));
    const pick = startPick();
    const settled = track(pick);
    const overlay = screen.getByTestId('dashboard-composer-overlay');
    const outside = document.createElement('p');
    outside.textContent = 'Not in a panel';
    overlay.parentElement!.parentElement!.appendChild(outside);

    fireEvent.pointerDown(overlay, { clientX: 200, clientY: 350, button: 0 });
    window.getSelection()!.selectAllChildren(outside);
    fireEvent.pointerUp(overlay, { clientX: 300, clientY: 350 });
    await act(async () => {});

    expect(settled).not.toHaveBeenCalled();
  });

  it('keeps the tools host out of picking, inside the overlay, and removes it when the session ends', async () => {
    const { session, startPick } = setup();
    const host = session.getToolsHost()!;
    await nextFrame();
    const button = document.createElement('button');
    host.appendChild(button);
    const pick = startPick();
    const settled = track(pick);

    expect(host.closest('[data-composer-capture-exclude]')).not.toBeNull();
    fireEvent.pointerDown(button, { clientX: 200, clientY: 350, button: 0 });
    fireEvent.pointerUp(button, { clientX: 200, clientY: 350 });
    fireEvent.click(button, { clientX: 200, clientY: 350 });
    await act(async () => {});
    expect(settled).not.toHaveBeenCalled();

    act(() => {
      session.exit();
    });
    expect(host.isConnected).toBe(false);
    expect(session.getToolsHost()).toBeNull();
  });

  it('keeps the staged removal outline of a partly visible panel inside the overlay', () => {
    const { annotate } = setup();
    panelRect = { left: 700, top: 600, width: 400, height: 300 };

    annotate([item({ state: 'staged', tone: 'remove' })]);

    expect(screen.getByTestId('composer-annotation-outline-a')).toHaveStyle({ width: '324px', height: '168px' });
  });

  it('draws an element marked for removal in the error colour while staged, with a trash icon on its pin', () => {
    const { annotate } = setup();
    annotate([item({ state: 'staged', tone: 'remove' })]);

    const theme = createTheme();
    expect(screen.getByTestId('composer-annotation-outline-a')).toHaveStyle({
      outline: `2px dashed ${theme.colors.error.border}`,
    });
    const pin = screen.getByRole('button', { name: 'Comment 1, marked for removal' });
    expect(pin).toHaveStyle({ background: theme.colors.error.main });
    expect(pin.querySelector('svg, [class*="Icon"], div')).not.toBeNull();
  });

  it("draws a Text pick's selection on its element", () => {
    const { annotate } = setup();
    annotate([item({ textRects: [{ x: 0.1, y: 0.5, width: 0.5, height: 0.1 }] })]);

    expect(screen.getByTestId('composer-annotation-text-a-0')).toHaveStyle({
      left: '140px',
      top: '350px',
      width: '200px',
      height: '30px',
    });
  });
});
