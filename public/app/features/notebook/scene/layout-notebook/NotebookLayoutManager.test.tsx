import { act, fireEvent, render, screen, userEvent, waitFor, within } from 'test/test-utils';

import { AppEvents, CoreApp } from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { selectors } from '@grafana/e2e-selectors';
import { setPluginImportUtils } from '@grafana/runtime';
import {
  sceneGraph,
  SceneReactObject,
  SceneRefreshPicker,
  SceneTimePicker,
  SceneTimeRange,
  VizPanel,
} from '@grafana/scenes';
import { type DataQuery } from '@grafana/schema';
import { appEvents } from 'app/core/app_events';
import { contextSrv } from 'app/core/services/context_srv';
import { PanelTimeRange } from 'app/features/dashboard-scene/scene/panel-timerange/PanelTimeRange';
import { buildVizPanelState } from 'app/features/dashboard-scene/serialization/layoutSerializers/utils';
import { getQueryRunnerFor } from 'app/features/dashboard-scene/utils/getQueryRunnerFor';
import { getVizSuggestionForQuery } from 'app/features/dashboard-scene/utils/getVizSuggestionForQuery';
import { useQueryLibraryContext } from 'app/features/explore/QueryLibrary/QueryLibraryContext';
import { defaultVisualizationPanelKind, type NotebookLayoutKind } from 'app/features/notebook/types';
import { gaugePanelChangedHandler } from 'app/plugins/panel/gauge/migrations';
import { statPanelChangedHandler } from 'app/plugins/panel/stat/StatMigrations';
import { ShowConfirmModalEvent } from 'app/types/events';

import { NotebookAnalytics } from '../../analytics/main';
import { type NotebookEditHistory } from '../NotebookEditHistory';
import { NotebookScene } from '../NotebookScene';

// CodeMirror does not run in jsdom; a textarea carries readOnly into the DOM so the edit-mode
// propagation is observable end to end. It stands in for the caret the same way CodeCell.test.tsx
// does — a new `extensions` identity is what rebuilds CodeMirror's view plugins — which makes the
// manager -> frame -> renderer -> cell wiring observable here.
// Real InternalCodeMirrorEditor never sees a raw re-render-fresh `extensions` array either: useCodeMirrorSetup.tsx
// wraps it in useShallowStable precisely because callers pass inline literals on every render (its own
// doc comment says so). Without reproducing that here, every markdown cell's own three-item baseline
// would re-fire this stub's fake focus effect on every keystroke, stealing focus back from whatever
// cell the reader is actually typing into — useStableExtensions below is what keeps the identity (and
// so the effect) stable across a re-render that does not actually change what's requested.
// Minted names are random in production. Most tests here are about layout, not naming, so they get the
// old counter-style names (`paragraph-1`, `paragraph-2`) to keep their assertions readable; the
// "element names" describe switches the real implementation back on.
let useRealElementNames = false;
jest.mock('../../elementName', () => {
  const actual = jest.requireActual('../../elementName');
  return {
    ...actual,
    mintElementName: (base: string, isTaken: (name: string) => boolean) => {
      if (useRealElementNames) {
        return actual.mintElementName(base, isTaken);
      }
      let n = 1;
      while (isTaken(`${base}-${n}`)) {
        n++;
      }
      return `${base}-${n}`;
    },
  };
});

jest.mock('@grafana/ui/internal', () => {
  // Required inside the factory, which jest hoists above the imports.
  const { useEffect, useRef } = require('react');

  function useStableExtensions(extensions: unknown[] | undefined) {
    const ref = useRef(extensions);
    const previous = ref.current;
    const sameLength = Array.isArray(previous) && Array.isArray(extensions) && previous.length === extensions.length;
    const shallowEqual = previous === extensions || (sameLength && previous.every((v, i) => v === extensions[i]));
    if (!shallowEqual) {
      ref.current = extensions;
    }
    return ref.current;
  }

  return {
    ...jest.requireActual('@grafana/ui/internal'),
    InternalCodeMirrorEditor: ({
      value,
      readOnly,
      extensions,
      onChange,
      'aria-label': ariaLabel,
    }: {
      value: string;
      readOnly?: boolean;
      extensions?: unknown[];
      onChange?: (value: string) => void;
      'aria-label'?: string;
    }) => {
      const ref = useRef(null);
      const stableExtensions = useStableExtensions(extensions);
      // One more than each cell's baseline: markdown cells pass live preview, scroll margin, and the
      // Enter, arrow-key, and backspace keymaps (their placeholder is a prop); code cells pass scroll
      // margin and the arrow-key and backspace keymaps. The extra entry is the focus request.
      const focusThreshold = ariaLabel === 'Markdown' ? 6 : 4;

      useEffect(() => {
        if (!stableExtensions || stableExtensions.length < focusThreshold) {
          return;
        }

        const frame = requestAnimationFrame(() => ref.current?.focus());
        return () => cancelAnimationFrame(frame);
      }, [stableExtensions, focusThreshold]);

      return (
        <textarea
          ref={ref}
          aria-label={ariaLabel}
          // Controlled: every markdown cell resets its own buffer via onChange -> setCellContent, and
          // a real InternalCodeMirrorEditor's `value` is genuinely controlled too — an uncontrolled stub would
          // leave stale text in the DOM across that reset, which nothing in a real browser would ever do.
          value={value}
          readOnly={readOnly}
          onChange={(event) => onChange?.(event.currentTarget.value)}
          onKeyDown={(event) => {
            if (
              event.key === 'Backspace' &&
              !event.ctrlKey &&
              !event.metaKey &&
              !event.altKey &&
              !event.shiftKey &&
              extensions
            ) {
              const { EditorState } = require('@codemirror/state');
              const { keymap } = require('@codemirror/view');
              const state = EditorState.create({ doc: value, extensions });
              for (const bindings of state.facet(keymap)) {
                for (const binding of bindings) {
                  if (binding.key === 'Backspace' && binding.run?.({ state })) {
                    event.preventDefault();
                    return;
                  }
                }
              }
            }
          }}
        />
      );
    },
  };
});

// PanelQueryEditor pulls in datasource-picker/query-editor machinery with its own dedicated coverage
// in PanelQueryEditor.test.tsx — this file only cares whether inserting or converting a cell into a
// panel lands the right VizPanel on the manager, not whether the inline editor itself renders.
jest.mock('./PanelQueryEditor', () => ({
  PanelQueryEditor: () => <div data-testid="panel-query-editor-stub" />,
}));

import { NotebookCellItem } from './NotebookCellItem';
import { NotebookLayoutManager, splitSeed } from './NotebookLayoutManager';
import { deserializeFrozenAnnotations, freezeAnnotation, serializeFrozenAnnotations } from './frozenAnnotations';
import { setQueryRunnerQueries } from './setQueryRunnerQueries';

const DRAG_HANDLE_SELECTOR = '[data-rfd-drag-handle-draggable-id]';

// The suggestion pipeline is covered by getVizSuggestionForQuery's own tests.
jest.mock('app/features/dashboard-scene/utils/getVizSuggestionForQuery', () => ({
  getVizSuggestionForQuery: jest.fn(),
}));

jest.mock('app/features/explore/QueryLibrary/QueryLibraryContext', () => ({
  useQueryLibraryContext: jest.fn(),
}));

const mockGetVizSuggestionForQuery = getVizSuggestionForQuery as jest.Mock;
const mockUseQueryLibraryContext = useQueryLibraryContext as jest.Mock;

beforeEach(() => {
  mockUseQueryLibraryContext.mockReturnValue({ openDrawer: jest.fn(), queryLibraryEnabled: false });
  jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(false);
});

setPluginImportUtils({
  importPanelPlugin: async (id) => {
    const plugin = getPanelPlugin({ id }).useFieldConfig();
    if (id === 'stat') {
      plugin.setPanelChangeHandler(statPanelChangedHandler);
    } else if (id === 'gauge') {
      plugin.setPanelChangeHandler(gaugePanelChangedHandler);
    }
    return plugin;
  },
  getPanelPluginFromCache: () => undefined,
});

function buildManager(cells: NotebookCellItem[], isEditing?: boolean) {
  // The renderer reads the time range via sceneGraph.getTimeRange, which resolves the nearest
  // $timeRange up the graph — attaching it to the manager keeps the test root-agnostic.
  return new NotebookLayoutManager({
    cells,
    title: 'My notebook',
    tags: ['incident', 'checkout'],
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    isEditing,
  });
}

function attachScene(manager: NotebookLayoutManager): NotebookScene {
  return new NotebookScene({
    title: 'My notebook',
    body: manager,
    $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
    timePicker: new SceneTimePicker({}),
    refreshPicker: new SceneRefreshPicker({}),
  });
}

function attachHistory(manager: NotebookLayoutManager): NotebookEditHistory {
  return attachScene(manager).editHistory;
}

function renderManager(manager: NotebookLayoutManager) {
  return { manager, ...render(<manager.Component model={manager} />) };
}

function renderNotebook(isEditing?: boolean) {
  const cells = [
    new NotebookCellItem({
      elementName: 'md1',
      source: 'assistant',
      content: { kind: 'Markdown', spec: { text: 'Hello notebook' } },
    }),
    new NotebookCellItem({ elementName: 'hidden-panel', source: 'user', collapsed: true }),
  ];

  return renderManager(buildManager(cells, isEditing));
}

/** Narrative cells only, so a drag test involves no panel plugin loading. */
function buildNarrativeCells(names: string[]) {
  return names.map(
    (name) =>
      new NotebookCellItem({
        elementName: name,
        source: 'user',
        content: { kind: 'Markdown', spec: { text: `Cell ${name}` } },
      })
  );
}

function cellNames(manager: NotebookLayoutManager) {
  return manager.state.cells.map((cell) => cell.state.elementName);
}

function panelCell(elementName: string, queries?: DataQuery[]) {
  const panel = new VizPanel(buildVizPanelState(defaultVisualizationPanelKind(), 1));
  const runner = getQueryRunnerFor(panel)!;
  if (queries) {
    setQueryRunnerQueries(runner, queries);
  }
  return { cell: new NotebookCellItem({ elementName, source: 'user', body: panel }), runner };
}

function panelCellWithOwnTimeOverride(elementName: string, timeFrom: string) {
  const panelKind = defaultVisualizationPanelKind();
  const panel = new VizPanel(
    buildVizPanelState(
      {
        ...panelKind,
        spec: {
          ...panelKind.spec,
          data: {
            ...panelKind.spec.data,
            spec: { ...panelKind.spec.data.spec, queryOptions: { ...panelKind.spec.data.spec.queryOptions, timeFrom } },
          },
        },
      },
      1
    )
  );
  return { cell: new NotebookCellItem({ elementName, source: 'user', body: panel }), panel };
}

function withExpr(query: DataQuery, expr: string): DataQuery {
  return { ...query, expr } as DataQuery;
}

// The document header's tag field loads the library's tags. Stubbed so its async load cannot land
// outside act(); everything else in this module stays real.
jest.mock('../../list/notebookSearchApi', () => ({
  ...jest.requireActual('../../list/notebookSearchApi'),
  useLazyNotebookFieldFacetQuery: jest.fn(() => [jest.fn().mockResolvedValue({ data: undefined })]),
}));

describe('NotebookLayoutManager', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('renders the document header with title and tags', async () => {
    renderNotebook();

    expect(screen.getByRole('heading', { name: 'My notebook' })).toBeInTheDocument();
    expect(screen.getByText('incident')).toBeInTheDocument();
    expect(screen.getByText('checkout')).toBeInTheDocument();
  });

  // The time picker above the document already shows it.
  it('leaves the time range out of the header on screen', async () => {
    renderNotebook();

    expect(screen.queryByText('Time')).not.toBeInTheDocument();
  });

  it('shows the time range in the header when asked to', async () => {
    const manager = buildManager([]);
    manager.setState({ showTimeRange: true });
    renderManager(manager);

    expect(screen.getByText('Time')).toBeInTheDocument();
    expect(screen.queryByText(/now-6h/)).not.toBeInTheDocument();
  });

  it('renders a narrative markdown cell and shows a collapsed cell by name only', async () => {
    renderNotebook();

    // Markdown content is rendered as sanitized HTML after mount.
    expect(await screen.findByText('Hello notebook')).toBeInTheDocument();
    // The collapsed cell renders only its element name, not its content.
    expect(screen.getByText('hidden-panel')).toBeInTheDocument();
  });

  describe('add cell controls', () => {
    it('does not offer them outside edit mode', () => {
      renderNotebook();

      expect(screen.queryByRole('button', { name: 'Click to add above' })).not.toBeInTheDocument();
    });

    // One "+" per cell — two real cells plus the trailing empty one the invariant appends.
    it('renders one add button per cell in edit mode', async () => {
      renderNotebook(true);

      await screen.findAllByRole('textbox', { name: 'Markdown' });
      expect(screen.getAllByRole('button', { name: 'Click to add above' })).toHaveLength(3);
    });

    // Revealed by hovering the cell, and carried along when the cell is reordered.
    it("places the add button inside its own cell's frame", async () => {
      renderNotebook(true);

      const frame = (await screen.findByText('Hello notebook')).closest<HTMLElement>('[data-rfd-draggable-id]');

      expect(frame).not.toBeNull();
      expect(within(frame!).getByRole('button', { name: 'Click to add above' })).toBeInTheDocument();
    });

    // The trailing-invariant bootstrap gives an empty notebook a first cell immediately (see 'the
    // trailing empty cell' describe), so it never actually renders with zero add buttons.
    it('renders an add button once an empty notebook gets its first cell', () => {
      renderManager(buildManager([], true));

      expect(screen.getAllByRole('button', { name: 'Click to add above' })).toHaveLength(1);
    });

    it('opens the block type menu', async () => {
      const { user } = renderNotebook(true);

      await user.click(screen.getAllByRole('button', { name: 'Click to add above' })[0]);

      expect(screen.getByRole('menu')).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Heading' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Paragraph' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Code' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Visualization' })).toBeInTheDocument();
    });

    it('opens the saved-queries drawer with the Notebook context and inserts the selected query on selection', async () => {
      const openDrawer = jest.fn();
      mockUseQueryLibraryContext.mockReturnValue({ openDrawer, queryLibraryEnabled: true });
      jest.spyOn(contextSrv, 'hasPermission').mockReturnValue(true);
      const suggestion = {
        pluginId: 'barchart',
        name: 'barchart',
        description: '',
        options: {},
        fieldConfig: { defaults: {}, overrides: [] },
        hash: '0',
        score: 100,
      };
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await user.click(screen.getAllByRole('button', { name: 'Click to add above' })[0]);
      fireEvent.keyDown(screen.getByRole('menuitem', { name: 'Visualization' }), { key: 'ArrowRight' });
      const submenu = within(await screen.findByTestId(selectors.components.Menu.SubMenu.container));
      fireEvent.click(submenu.getByRole('menuitem', { name: 'New from Saved Queries' }));

      expect(openDrawer).toHaveBeenCalledWith(expect.objectContaining({ options: { context: CoreApp.Notebook } }));

      const query: DataQuery = { refId: 'A', datasource: { uid: 'test-ds' } };
      await act(async () => {
        await openDrawer.mock.calls[0][0].onSelectQuery(query, 'My query title');
      });

      expect(cellNames(manager)).toEqual(['visualization-1', 'a', 'b', 'paragraph-1']);
      expect(manager.state.cells[0].state.body?.state.pluginId).toBe('barchart');
      expect(manager.state.cells[0].state.body?.state.title).toBe('My query title');
    });
  });

  describe('footer add row', () => {
    it('does not render outside edit mode', () => {
      renderNotebook();

      expect(screen.queryByRole('button', { name: 'Heading' })).not.toBeInTheDocument();
    });

    it('always renders its four labeled buttons in edit mode', () => {
      renderNotebook(true);

      expect(screen.getByRole('button', { name: 'Heading' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Paragraph' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Code' })).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Visualization' })).toBeInTheDocument();
    });

    // No menu — each footer button is already a single fixed type, so it inserts directly.
    it('appends the picked type at the end with no menu', async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await user.click(screen.getByRole('button', { name: 'Code' }));

      expect(screen.queryByRole('menu')).not.toBeInTheDocument();
      expect(cellNames(manager)).toEqual(['a', 'b', 'code-1', 'paragraph-1']);
    });
  });

  // The "always one more empty block ready" invariant: unlike the old dedicated prompt component,
  // there is no separate prompt any more. The trailing cell in `cells` itself is always an empty,
  // placeholder-showing markdown editor, and offers the same "/" menu any empty markdown cell does
  // (see NotebookCellRenderer/NotebookLayoutManager's own setCellContent doc comment).
  describe('the trailing empty cell', () => {
    async function trailingTextbox() {
      const editors = await screen.findAllByRole('textbox', { name: 'Markdown' });
      return editors[editors.length - 1];
    }

    it('is not rendered outside edit mode', () => {
      renderManager(buildManager([], false));

      expect(screen.queryByRole('textbox', { name: 'Markdown' })).not.toBeInTheDocument();
    });

    // A brand-new notebook gets its first cell for free, so a reader can start typing immediately.
    it('gives an empty notebook its first cell', async () => {
      renderManager(buildManager([], true));

      expect(await screen.findAllByRole('textbox', { name: 'Markdown' })).toHaveLength(1);
    });

    // A notebook whose last cell already has content — including a non-markdown or collapsed one —
    // still gets a fresh empty cell appended after it.
    it('appends a fresh empty cell after a notebook that already ends with content', () => {
      const { manager } = renderNotebook(true);

      expect(cellNames(manager)).toEqual(['md1', 'hidden-panel', 'paragraph-1']);
      expect(manager.state.cells[2].state.content).toEqual({ kind: 'Markdown', spec: { text: '' } });
    });

    // A markdown cell is a real cell rendered through the exact same path as any other — it isn't
    // excluded from the notebook's own drag-and-drop wiring the way the old dedicated prompt was.
    it('renders like any other cell, inside its own draggable frame', async () => {
      renderManager(buildManager([], true));

      expect((await trailingTextbox()).closest('[data-rfd-draggable-id]')).not.toBeNull();
    });

    it('opens the block type menu on a lone "/"', async () => {
      const { user } = renderManager(buildManager([], true));

      await user.type(await trailingTextbox(), '/');

      expect(screen.getByRole('menu')).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Heading' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Paragraph' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Code' })).toBeInTheDocument();
      expect(screen.getByRole('menuitem', { name: 'Visualization' })).toBeInTheDocument();
    });

    // Regular typing (anything but a lone "/") never opens the menu — it is just markdown text.
    it('leaves plain typing alone', async () => {
      const { user } = renderManager(buildManager([], true));

      await user.type(await trailingTextbox(), 'Hello');

      expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    });

    // The bug fixed earlier this session: the menu opening but never closing again once the "/" it
    // was keyed off was gone.
    it('closes the menu once the "/" is backspaced away', async () => {
      const { user } = renderManager(buildManager([], true));

      const editor = await trailingTextbox();
      await user.type(editor, '/');
      expect(screen.getByRole('menu')).toBeInTheDocument();

      await user.type(editor, '{Backspace}');
      expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    });

    // The reader should not have to finish or commit a paragraph before starting the next one.
    it('reveals a second, empty trailing cell as soon as the first has content', async () => {
      const { user } = renderManager(buildManager([], true));

      await user.type(await trailingTextbox(), 'Hello');

      const editors = screen.getAllByRole('textbox', { name: 'Markdown' });
      expect(editors).toHaveLength(2);
      expect(editors[1]).toHaveValue('');
    });

    // Pins the fix from earlier this session: the "/" itself is committed to the cell like any other
    // keystroke (so the underlying editor can reconcile it away again once a type is picked, rather
    // than leaving a stray "/" behind) — which means it reveals a further trailing cell exactly the
    // same way any other first keystroke does. That's a deliberate side effect, not a special case.
    it('reveals a further cell from a lone "/" the same way any other keystroke does', async () => {
      const { user } = renderManager(buildManager([], true));

      await user.type(await trailingTextbox(), '/');

      expect(screen.getAllByRole('textbox', { name: 'Markdown' })).toHaveLength(2);
    });

    // Moving on to type in the revealed sibling must not disturb its own content or focus — and, since
    // that sibling is now itself the trailing cell, typing into it reveals a third one in turn.
    it('keeps typing into each newly revealed trailing cell without disturbing the others', async () => {
      const { manager, user } = renderManager(buildManager([], true));

      await user.type(await trailingTextbox(), 'Hello');
      const sibling = screen.getAllByRole('textbox', { name: 'Markdown' })[1];
      await user.type(sibling, 'World');

      expect(cellNames(manager)).toEqual(['paragraph-1', 'paragraph-2', 'paragraph-3']);
      expect(manager.state.cells[0].state.content).toEqual({ kind: 'Markdown', spec: { text: 'Hello' } });
      const editors = screen.getAllByRole('textbox', { name: 'Markdown' });
      expect(editors).toHaveLength(3);
      const worldEditor = editors.find((editor) => (editor as HTMLTextAreaElement).value === 'World');
      expect(worldEditor).toHaveFocus();
    });

    // Picking a type that keeps content.kind the same (Paragraph, Heading) converts the trailing cell
    // in place and returns focus to it — the focusRequestId nonce-refire fix from earlier this session.
    // Typing the "/" already revealed a second trailing cell (see the previous test), so there are two
    // by the time the pick happens — the caret belongs on the first, the one that was actually picked.
    it('converts the trailing cell in place and keeps the caret on it', async () => {
      const { manager, user } = renderManager(buildManager([], true));

      await user.type(await trailingTextbox(), '/');
      await user.click(screen.getByRole('menuitem', { name: 'Paragraph' }));

      expect(cellNames(manager)).toEqual(['paragraph-1', 'paragraph-2']);
      await waitFor(() => expect(screen.getAllByRole('textbox', { name: 'Markdown' })[0]).toHaveFocus());
    });
  });

  describe('cell actions', () => {
    // The bar is inert until its cell is hovered (see NotebookCellFrame), and jsdom does not apply
    // :hover styles, so nothing here can reveal it. These tests are about what the buttons do once
    // reached, not about the reveal, so they opt out of user-event's pointer-events assertion — the
    // gating itself is pinned in NotebookCellFrame.test.tsx.
    const reachActions = () => userEvent.setup({ pointerEventsCheck: 0 });
    const chooseCellAction = async (action: string, index: number) => {
      const user = reachActions();
      await user.click(screen.getAllByRole('button', { name: 'Block actions' })[index]);
      await user.click(await screen.findByRole('menuitem', { name: action }));
    };

    it('does not offer them outside edit mode', () => {
      renderNotebook();

      expect(screen.queryByRole('button', { name: 'Duplicate block' })).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Delete block' })).not.toBeInTheDocument();
    });

    // renderNotebook's two given cells plus the trailing-invariant cell the bootstrap effect appends
    // after them (its last cell — the collapsed panel — is not an empty markdown cell either).
    it('offers duplicate and delete through every cell menu in edit mode', async () => {
      renderNotebook(true);

      const menus = screen.getAllByRole('button', { name: 'Block actions' });
      expect(menus).toHaveLength(3);
      const user = reachActions();
      for (const menu of menus) {
        await user.click(menu);
        expect(await screen.findByRole('menuitem', { name: 'Duplicate block' })).toBeInTheDocument();
        expect(screen.getByRole('menuitem', { name: 'Delete block' })).toBeInTheDocument();
        await user.keyboard('{Escape}');
      }
    });

    // Inside the frame, so the existing hover rule reveals them with the rest of the cell's controls
    // rather than needing a second mechanism.
    it('places them inside the frame of their own cell', async () => {
      renderNotebook(true);

      const frame = (await screen.findByText('Hello notebook')).closest<HTMLElement>('[data-rfd-draggable-id]');

      expect(within(frame!).getByRole('button', { name: 'Block actions' })).toBeInTheDocument();
    });

    // ModalsContextProvider (which test-utils' render supplies) tracks the confirmation but ModalRoot,
    // which renders it, is not in the tree — so the event is what these two assert on.
    it('asks before deleting rather than deleting outright', async () => {
      const publish = jest.spyOn(appEvents, 'publish');
      const { manager } = renderManager(buildManager(buildNarrativeCells(['a', 'b', 'c']), true));

      await chooseCellAction('Delete block', 1);

      expect(publish).toHaveBeenCalledTimes(1);
      expect(publish.mock.calls[0][0]).toBeInstanceOf(ShowConfirmModalEvent);
      // Plus the trailing-invariant cell appended after 'c' (not an empty markdown cell itself).
      expect(cellNames(manager)).toEqual(['a', 'b', 'c', 'paragraph-1']);
    });

    it('deletes the cell it belongs to once confirmed', async () => {
      const publish = jest.spyOn(appEvents, 'publish');
      const { manager } = renderManager(buildManager(buildNarrativeCells(['a', 'b', 'c']), true));

      await chooseCellAction('Delete block', 1);
      act(() => {
        // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
        (publish.mock.calls[0][0] as ShowConfirmModalEvent).payload.onConfirm?.();
      });

      expect(cellNames(manager)).toEqual(['a', 'c', 'paragraph-1']);
    });

    // Each content kind through the same wiring; which shapes count as discardable is pinned in
    // cellEmptiness.test.ts rather than re-asserted through a render here.
    it.each([
      ['an untouched paragraph', { kind: 'Markdown' as const, spec: { text: '' } }],
      ['a code block with no code', { kind: 'Code' as const, spec: { language: 'sql', code: '' } }],
    ])('deletes %s outright, without asking', async (_label, content) => {
      const publish = jest.spyOn(appEvents, 'publish');
      const { manager } = renderManager(
        buildManager(
          [
            ...buildNarrativeCells(['a']),
            new NotebookCellItem({ elementName: 'blank', source: 'user', content }),
            ...buildNarrativeCells(['b']),
          ],
          true
        )
      );

      await chooseCellAction('Delete block', 1);

      expect(publish).not.toHaveBeenCalled();
      // Plus the trailing-invariant cell appended after 'b'.
      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-1']);
    });

    // A panel carries no `content`, so it is never discardable — emptiness cannot be read off its
    // queries when every viz type but the notebook's own holds content elsewhere.
    it('asks before deleting a panel', async () => {
      const publish = jest.spyOn(appEvents, 'publish');
      const { cell } = panelCell('latency');
      // Collapsed so the cell renders as just its name: loading a live panel's plugin has its own
      // coverage, and what the frame renders is beside the point here.
      cell.setState({ collapsed: true });
      const { manager } = renderManager(buildManager([cell], true));

      await chooseCellAction('Delete block', 0);

      expect(publish.mock.calls[0][0]).toBeInstanceOf(ShowConfirmModalEvent);
      expect(cellNames(manager)).toEqual(['latency', 'paragraph-1']);
    });

    it('duplicates the cell directly below itself', async () => {
      const { manager } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await chooseCellAction('Duplicate block', 0);

      // Plus the trailing-invariant cell appended after 'b'.
      expect(cellNames(manager)).toEqual(['a', 'paragraph-2', 'b', 'paragraph-1']);
    });

    // A copy is a new cell: sharing the original's id would have the server read two cells as one.
    it('gives the copy no id, and leaves the original its own', () => {
      const manager = buildManager(buildNarrativeCells(['a', 'b']), true);
      manager.state.cells[0].setState({ id: '00000000-0000-4000-8000-000000000001' });
      attachScene(manager);

      manager.duplicateCell(manager.state.cells[0]);

      expect(manager.state.cells.map((cell) => cell.state.id)).toEqual([
        '00000000-0000-4000-8000-000000000001',
        undefined,
        undefined,
        undefined,
      ]);
    });

    it('gives every cell of a duplicated layout no id, since the copy is a new set of cells', () => {
      const manager = buildManager(buildNarrativeCells(['a', 'b']), true);
      manager.state.cells[0].setState({ id: '00000000-0000-4000-8000-000000000001' });

      const copy = manager.duplicate();

      expect(copy.state.cells.map((cell) => cell.state.id)).toEqual([undefined, undefined, undefined]);
      expect(manager.state.cells[0].state.id).toBe('00000000-0000-4000-8000-000000000001');
    });

    // A copy is a new cell: sharing the original's id would have the server read two cells as one.
    it('gives the copy no id, and leaves the original its own', () => {
      const manager = buildManager(buildNarrativeCells(['a', 'b']), true);
      manager.state.cells[0].setState({ id: '00000000-0000-4000-8000-000000000001' });
      attachScene(manager);

      manager.duplicateCell(manager.state.cells[0]);

      expect(manager.state.cells.map((cell) => cell.state.id)).toEqual([
        '00000000-0000-4000-8000-000000000001',
        undefined,
        undefined,
        undefined,
      ]);
    });

    it('gives every cell of a duplicated layout no id, since the copy is a new set of cells', () => {
      const manager = buildManager(buildNarrativeCells(['a', 'b']), true);
      manager.state.cells[0].setState({ id: '00000000-0000-4000-8000-000000000001' });

      const copy = manager.duplicate();

      expect(copy.state.cells.map((cell) => cell.state.id)).toEqual([undefined, undefined, undefined]);
      expect(manager.state.cells[0].state.id).toBe('00000000-0000-4000-8000-000000000001');
    });
  });

  describe('reporting the blocks people insert', () => {
    function buildReporting(names: string[]) {
      const manager = buildManager(buildNarrativeCells(names), true);
      attachScene(manager).setState({ uid: 'nb-1' });
      return manager;
    }

    beforeEach(() => {
      jest.spyOn(NotebookAnalytics, 'blockInserted').mockImplementation(() => {});
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('reports a block picked from the add button above a cell', async () => {
      const { user } = renderManager(buildReporting(['a', 'b']));

      await user.click(screen.getAllByRole('button', { name: 'Click to add above' })[0]);
      await user.click(screen.getByRole('menuitem', { name: 'Heading' }));

      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledTimes(1);
      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledWith('nb-1', 'heading', 'plus_menu');
    });

    it('reports a block picked from the footer', async () => {
      const { user } = renderManager(buildReporting(['a']));

      await user.click(screen.getByRole('button', { name: 'Code' }));

      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledTimes(1);
      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledWith('nb-1', 'code', 'footer');
    });

    it('reports a block picked from the "/" menu', async () => {
      const { user } = renderManager(buildReporting(['a']));

      const editors = await screen.findAllByRole('textbox', { name: 'Markdown' });
      await user.type(editors[editors.length - 1], '/');
      await user.click(screen.getByRole('menuitem', { name: 'Code' }));

      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledTimes(1);
      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledWith('nb-1', 'code', 'slash_menu');
    });

    // Picking Paragraph in an empty paragraph changes nothing, and it is still a block somebody asked for.
    it('reports a pick from the "/" menu that left the cell as it was', async () => {
      const { user } = renderManager(buildReporting(['a']));

      const editors = await screen.findAllByRole('textbox', { name: 'Markdown' });
      await user.type(editors[editors.length - 1], '/');
      await user.click(screen.getByRole('menuitem', { name: 'Paragraph' }));

      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledWith('nb-1', 'paragraph', 'slash_menu');
    });

    it('describes a duplicated cell by the block it comes to', () => {
      const manager = buildReporting(['a']);
      manager.setState({
        cells: [
          ...manager.state.cells,
          new NotebookCellItem({
            elementName: 'title',
            source: 'user',
            content: { kind: 'Markdown', spec: { text: '## Checkout' } },
          }),
          new NotebookCellItem({
            elementName: 'snippet',
            source: 'user',
            content: { kind: 'Code', spec: { language: 'sql', code: 'select 1' } },
          }),
          panelCell('chart').cell,
        ],
      });
      const [paragraph, heading, code, panel] = manager.state.cells;

      manager.duplicateCell(paragraph, 'duplicate');
      manager.duplicateCell(heading, 'duplicate');
      manager.duplicateCell(code, 'duplicate');
      manager.duplicateCell(panel, 'duplicate');

      expect(jest.mocked(NotebookAnalytics.blockInserted).mock.calls).toEqual([
        ['nb-1', 'paragraph', 'duplicate'],
        ['nb-1', 'heading', 'duplicate'],
        ['nb-1', 'code', 'duplicate'],
        ['nb-1', 'visualization', 'duplicate'],
      ]);
    });

    // Programmatic callers, such as the mutation API, and the empty block the editor keeps at the bottom
    // are not somebody choosing a block.
    it('reports nothing for an insert that no control asked for', () => {
      const manager = buildReporting(['a']);

      manager.addCell('code', 1);
      manager.appendSystemCell(manager.state.cells.length);
      manager.insertCellAfter(manager.state.cells[0]);
      manager.duplicateCell(manager.state.cells[0]);

      expect(NotebookAnalytics.blockInserted).not.toHaveBeenCalled();
    });

    it('reports nothing for a manager with no notebook above it', () => {
      const manager = buildManager(buildNarrativeCells(['a']), true);

      manager.addCell('code', 1, 'footer');

      expect(NotebookAnalytics.blockInserted).not.toHaveBeenCalled();
    });
  });

  describe('duplicateCell', () => {
    it('copies the content rather than sharing it', () => {
      const manager = buildManager(buildNarrativeCells(['a']));

      manager.duplicateCell(manager.state.cells[0]);

      const [original, copy] = manager.state.cells;
      expect(copy.state.content).toEqual({ kind: 'Markdown', spec: { text: 'Cell a' } });
      expect(copy.state.content).not.toBe(original.state.content);

      // In-place edits (or a setState that reuses spec) must not leak across the pair.
      if (original.state.content?.kind === 'Markdown') {
        original.state.content.spec.text = 'changed';
      }
      expect(copy.state.content).toEqual({ kind: 'Markdown', spec: { text: 'Cell a' } });
    });

    // serialize() writes elementName as the key into the notebook's `elements` map, so a shared name
    // would collapse the two cells into one element on the next round-trip — an alias, not a copy.
    it('gives the copy an unused element name', () => {
      const manager = buildManager(buildNarrativeCells(['a']));

      manager.duplicateCell(manager.state.cells[0]);
      manager.duplicateCell(manager.state.cells[0]);

      expect(cellNames(manager)).toEqual(['a', 'paragraph-2', 'paragraph-1']);
    });

    // A reused panel-<id> key collides in findVizPanelByKey and in the panelId that feeds query caching.
    it('rekeys a duplicated panel cell', () => {
      const manager = buildManager([
        new NotebookCellItem({
          elementName: 'latency',
          source: 'user',
          body: new VizPanel({ key: 'panel-1', pluginId: 'timeseries' }),
        }),
      ]);

      manager.duplicateCell(manager.state.cells[0]);

      const keys = manager.getVizPanels().map((panel) => panel.state.key);
      expect(new Set(keys).size).toBe(2);
    });

    it('duplicates panel content with independently cloned header metadata', () => {
      const headerNode = <span>Panel annotation</span>;
      const titleNode = <span>Panel context</span>;
      const panel = new VizPanel({
        key: 'panel-1',
        title: 'Latency',
        pluginId: 'timeseries',
        options: { legend: { showLegend: true } },
        headerActions: new SceneReactObject({ reactNode: headerNode }),
        titleItems: [new SceneReactObject({ reactNode: titleNode })],
      });
      const cell = new NotebookCellItem({ elementName: 'latency', source: 'user', body: panel });
      const manager = buildManager([cell], true);

      manager.duplicateCell(cell);

      const copy = manager.state.cells[1].state.body!;
      expect(copy.state.title).toBe('Latency');
      expect(copy.state.pluginId).toBe('timeseries');
      expect(copy.state.options).toEqual({ legend: { showLegend: true } });
      expect(copy.state.headerActions).toMatchObject({ state: { reactNode: headerNode } });
      expect(copy.state.headerActions).not.toBe(panel.state.headerActions);
      expect(copy.state.titleItems).toHaveLength(2);
      expect(copy.state.titleItems).toEqual(
        expect.arrayContaining([expect.objectContaining({ state: expect.objectContaining({ reactNode: titleNode }) })])
      );
      expect(panel.state.titleItems).toHaveLength(2);
      expect(copy.state.titleItems).not.toBe(panel.state.titleItems);
    });

    it('ignores a cell that is not in the notebook', () => {
      const manager = buildManager(buildNarrativeCells(['a']));

      manager.duplicateCell(buildNarrativeCells(['stranger'])[0]);

      expect(cellNames(manager)).toEqual(['a']);
    });

    it("clones a cell's own time range independently", () => {
      const { cell } = panelCell('latency');
      cell.setState({ $timeRange: new SceneTimeRange({ from: 'now-24h', to: 'now' }) });
      const manager = buildManager([cell]);

      manager.duplicateCell(manager.state.cells[0]);

      const [original, copy] = manager.state.cells;
      expect(copy.state.$timeRange?.state.from).toBe('now-24h');
      expect(copy.state.$timeRange).not.toBe(original.state.$timeRange);

      copy.state.$timeRange?.setState({ from: 'now-1h' });
      expect(original.state.$timeRange?.state.from).toBe('now-24h');
    });

    it("keeps a panel cell's frozen annotations on the copy", () => {
      const { cell } = panelCell('latency');
      const annotations = [freezeAnnotation({ name: 'Deploys', iconColor: 'blue' }, [])];
      cell.setState({ $data: deserializeFrozenAnnotations(annotations) });
      const manager = buildManager([cell]);

      manager.duplicateCell(manager.state.cells[0]);

      const [original, copy] = manager.state.cells;
      expect(serializeFrozenAnnotations(copy.state.$data)).toEqual(annotations);
      expect(copy.state.$data).not.toBe(original.state.$data);
    });
  });

  describe('addCell', () => {
    async function pickCode(user: ReturnType<typeof userEvent.setup>, trigger: HTMLElement) {
      await user.click(trigger);
      await user.click(screen.getByRole('menuitem', { name: 'Code' }));
    }

    async function pickParagraph(user: ReturnType<typeof userEvent.setup>, trigger: HTMLElement) {
      await user.click(trigger);
      await user.click(screen.getByRole('menuitem', { name: 'Paragraph' }));
    }

    async function pickHeading(user: ReturnType<typeof userEvent.setup>, trigger: HTMLElement) {
      await user.click(trigger);
      await user.click(screen.getByRole('menuitem', { name: 'Heading' }));
    }

    // The trailing empty cell every notebook always has is a markdown cell in its own right, not a
    // button — typing "/" into it opens the same menu the add buttons open, but picking a type from
    // it converts *that* cell in place (see NotebookCellRenderer's handlePick) rather than inserting
    // a fresh one alongside it the way an add button does. Always
    // re-queries the *current* last "Markdown" textbox rather than caching one, since the
    // trailing-invariant may have already appended a new one by the time this runs.
    async function pickFromTrailingCellMenu(user: ReturnType<typeof userEvent.setup>, itemName: string) {
      const editors = await screen.findAllByRole('textbox', { name: 'Markdown' });
      await user.type(editors[editors.length - 1], '/');
      await user.click(screen.getByRole('menuitem', { name: itemName }));
    }

    // Cell 'a' own add button, clicked, inserts above 'a' — the very first position, which the old
    // insert-below behaviour could not reach at all. 'paragraph-1' is the trailing-invariant cell the
    // bootstrap effect appends after 'b' before any of this happens.
    it('inserts an empty code cell where its own add button offered it', async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await pickCode(user, screen.getAllByRole('button', { name: 'Click to add above' })[0]);

      expect(cellNames(manager)).toEqual(['code-1', 'a', 'b', 'paragraph-1']);
      expect(manager.state.cells[0].state.content).toEqual({ kind: 'Code', spec: { language: '', code: '' } });
      // Inserted because a person asked for it, not because the assistant proposed it.
      expect(manager.state.cells[0].state.source).toBe('user');
    });

    it('inserts a visualization panel cell at the given index', () => {
      const manager = buildManager(buildNarrativeCells(['a', 'b']));

      manager.addCell('visualization', 1);

      expect(cellNames(manager)).toEqual(['a', 'visualization-1', 'b']);
      expect(manager.state.cells[1].state.content).toBeUndefined();
      expect(manager.state.cells[1].state.body?.state.pluginId).toBe('timeseries');
    });

    // The trailing empty cell's own add button offers its own position, so the new block lands
    // before that slot and the empty cell stays at the tail.
    it("inserts before the trailing empty slot when that slot's own add button is used", async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));
      const addButtons = screen.getAllByRole('button', { name: 'Click to add above' });

      await pickCode(user, addButtons[addButtons.length - 1]);

      expect(cellNames(manager)).toEqual(['a', 'b', 'code-1', 'paragraph-1']);
      expect(manager.state.cells[2].state.content).toEqual({ kind: 'Code', spec: { language: '', code: '' } });
      expect(manager.state.cells[3].state.content).toEqual({ kind: 'Markdown', spec: { text: '' } });
    });

    // Same insert-before-trailing path as Code above — Paragraph's starter content is already
    // empty markdown, identical to the trailing slot, so a convert-in-place used to be a no-op
    // on the undo stack. A fresh cell still has to land before the slot.
    it("inserts a paragraph before the trailing empty slot when that slot's own add button is used", async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));
      const addButtons = screen.getAllByRole('button', { name: 'Click to add above' });

      await pickParagraph(user, addButtons[addButtons.length - 1]);

      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-2', 'paragraph-1']);
      expect(manager.state.cells[2].state.content).toEqual({ kind: 'Markdown', spec: { text: '' } });
      expect(manager.state.cells[3].state.content).toEqual({ kind: 'Markdown', spec: { text: '' } });
    });

    // Typing the "/" is itself a real keystroke now (see the "trailing empty cell" describe above), so
    // it reveals a second trailing cell before the pick ever happens — the conversion lands on the
    // first one, which keeps the name ('paragraph-1') the invariant already gave it rather than a
    // fresh 'code-1' an add-button-triggered insert would use.
    it('converts the trailing cell in place from its own menu, rather than inserting a fresh one', async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await pickFromTrailingCellMenu(user, 'Code');

      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-1', 'paragraph-2']);
      expect(manager.state.cells[2].state.content).toEqual({ kind: 'Code', spec: { language: '', code: '' } });
    });

    it('converts the trailing cell into a panel, rather than leaving it narrative content', () => {
      const trailing = new NotebookCellItem({
        elementName: 'paragraph-1',
        source: 'user',
        content: { kind: 'Markdown', spec: { text: '' } },
      });
      const manager = buildManager([...buildNarrativeCells(['a', 'b']), trailing]);

      manager.convertCell(trailing, 'visualization');

      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-1']);
      expect(trailing.state.content).toBeUndefined();
      expect(trailing.state.body?.state.pluginId).toBe('timeseries');
    });

    it('keeps the untitled header visible when a block becomes a visualization during editing', () => {
      const manager = buildManager(buildNarrativeCells(['a']));
      const history = attachHistory(manager);
      const cell = manager.state.cells[0];
      manager.editModeChanged(true);

      manager.convertCell(cell, 'visualization');

      expect(cell.state.body?.state.hoverHeader).toBe(false);
      act(() => history.undo());
      expect(cell.state.body).toBeUndefined();
      act(() => history.redo());
      expect(cell.state.body?.state.hoverHeader).toBe(false);
      manager.editModeChanged(false);
      expect(cell.state.body?.state.hoverHeader).toBe(true);
    });

    // Two cells may legally share one elementName (see NotebookCellItem.onContentChange); converting
    // only one of them must not leave both pointing at the same `elements` map key.
    it('gives the converted cell a fresh element name when it shares one with a sibling', () => {
      const shared = new NotebookCellItem({
        elementName: 'shared',
        source: 'user',
        content: { kind: 'Markdown', spec: { text: 'a' } },
      });
      const sibling = new NotebookCellItem({
        elementName: 'shared',
        source: 'user',
        content: { kind: 'Markdown', spec: { text: 'a' } },
      });
      const manager = buildManager([shared, sibling]);

      manager.convertCell(shared, 'visualization');

      expect(shared.state.elementName).not.toBe('shared');
      expect(sibling.state.elementName).toBe('shared');
    });

    // The trailing-invariant bootstrap is the only control an empty notebook has, so this is the
    // sole path to a first cell.
    it('gives an empty notebook its first cell', async () => {
      const { manager, user } = renderManager(buildManager([], true));

      await pickFromTrailingCellMenu(user, 'Code');

      expect(cellNames(manager)).toEqual(['paragraph-1', 'paragraph-2']);
      expect(manager.state.cells[0].state.content).toEqual({ kind: 'Code', spec: { language: '', code: '' } });
    });

    // serialize() writes elementName as the key into the notebook's `elements` map, so a repeat would
    // collapse the two cells into one element on the next round-trip.
    it('gives every inserted cell an unused element name', () => {
      const manager = buildManager(buildNarrativeCells(['code-1']));

      manager.addCell('code', 1);
      manager.addCell('code', 2);

      expect(cellNames(manager)).toEqual(['code-1', 'code-2', 'code-3']);
    });

    // The cell arrives editable rather than needing a second interaction to become so — the notebook is
    // already in edit mode, which is the only way to reach the menu at all.
    it('renders the new cell as an editable code editor', async () => {
      const { user } = renderManager(buildManager([], true));

      await pickFromTrailingCellMenu(user, 'Code');

      expect(await screen.findByRole('textbox', { name: 'Code' })).not.toHaveAttribute('readonly');
      expect(screen.getByRole('combobox', { name: 'Code language' })).toBeInTheDocument();
    });

    // The reader asked for a block, so the caret belongs in it rather than one click away. It is also
    // a race the cell has to win: the block menu hands focus back to the button that opened it as it
    // closes.
    it('hands the caret to the new cell', async () => {
      const { user } = renderManager(buildManager([], true));

      await pickFromTrailingCellMenu(user, 'Code');

      await waitFor(() => expect(screen.getByRole('textbox', { name: 'Code' })).toHaveFocus());
    });

    // Only the newest one: every earlier cell keeps its content but gives up the caret, so a second
    // insertion does not leave two editors fighting over it.
    it('moves the caret on to the next cell it inserts', async () => {
      const { user } = renderManager(buildManager([], true));

      // Waits for the first cell's own (frame-deferred) focus request to land before the second
      // insertion starts — otherwise both requests are in flight at once and can settle in either order.
      await pickFromTrailingCellMenu(user, 'Code');
      await waitFor(() => expect(screen.getByRole('textbox', { name: 'Code' })).toHaveFocus());

      await pickFromTrailingCellMenu(user, 'Code');

      await waitFor(() => {
        const editors = screen.getAllByRole('textbox', { name: 'Code' });
        expect(editors).toHaveLength(2);
        expect(editors[0]).not.toHaveFocus();
        expect(editors[1]).toHaveFocus();
      });
    });

    // Cells the reader did not just insert are left alone, however they arrived.
    it('leaves the caret alone in a code cell the reader did not insert', async () => {
      const cells = [
        new NotebookCellItem({
          elementName: 'existing',
          source: 'assistant',
          content: { kind: 'Code', spec: { code: 'select 1', language: 'sql' } },
        }),
      ];
      renderManager(buildManager(cells, true));

      // The cell asks for the caret a frame late, so this has to outlast that window to mean anything.
      await act(() => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())));
      expect(screen.getByRole('textbox', { name: 'Code' })).not.toHaveFocus();
    });

    // Heading and paragraph are both markdown cells under the hood — the menu offers them separately
    // because that's how a reader thinks about what they're adding. 'paragraph-1' at the end is the
    // trailing-invariant cell the bootstrap effect already appended after 'b'.
    it('inserts a heading cell seeded with a heading marker', async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await pickHeading(user, screen.getAllByRole('button', { name: 'Click to add above' })[0]);

      expect(cellNames(manager)).toEqual(['heading-1', 'a', 'b', 'paragraph-1']);
      expect(manager.state.cells[0].state.content).toEqual({ kind: 'Markdown', spec: { text: '# ' } });
    });

    // Unlike 'heading-1' above, this insert's own default name collides with the trailing-invariant
    // cell's — 'paragraph-1' is already taken by the time this happens, so nextElementName gives the
    // newly-inserted cell 'paragraph-2' instead, even though it lands earlier in the list.
    it('inserts an empty paragraph cell', async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a', 'b']), true));

      await pickParagraph(user, screen.getAllByRole('button', { name: 'Click to add above' })[0]);

      expect(cellNames(manager)).toEqual(['paragraph-2', 'a', 'b', 'paragraph-1']);
      expect(manager.state.cells[0].state.content).toEqual({ kind: 'Markdown', spec: { text: '' } });
    });

    // The cell arrives editable and focused, same as a freshly inserted code cell. There are two
    // "Markdown" textboxes once it lands — the new cell and the prompt itself, reset to empty and
    // still present for the next block — so this checks that one of them has the caret, not a specific
    // one by role name alone.
    it('renders a freshly inserted paragraph cell as an editable, focused markdown editor', async () => {
      const { user } = renderManager(buildManager([], true));

      await pickFromTrailingCellMenu(user, 'Paragraph');

      await waitFor(() => {
        const editors = screen.getAllByRole('textbox', { name: 'Markdown' });
        expect(editors.some((editor) => editor === document.activeElement)).toBe(true);
      });
    });

    // What the renderer hands the caret to, so it has to be the cell that landed in the list.
    it('returns the inserted cell', () => {
      const manager = buildManager(buildNarrativeCells(['a']));

      expect(manager.addCell('code', 0)).toBe(manager.state.cells[0]);
    });
  });

  describe('addCellFromSavedQuery', () => {
    const query: DataQuery = { refId: 'A', datasource: { uid: 'test-ds' } };
    const suggestion = {
      pluginId: 'barchart',
      name: 'barchart',
      description: '',
      options: { showValue: 'always' },
      fieldConfig: { defaults: {}, overrides: [] },
      hash: '0',
      score: 100,
    };

    beforeEach(() => {
      mockGetVizSuggestionForQuery.mockReset();
    });

    it('inserts a visualization cell at the given index and applies the suggested viz type and the query', async () => {
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const manager = buildManager(buildNarrativeCells(['a', 'b']));

      const cell = await manager.addCellFromSavedQuery(1, query, 'My query title');

      expect(cellNames(manager)).toEqual(['a', 'visualization-1', 'b']);
      expect(cell?.state.body?.state).toMatchObject({
        pluginId: suggestion.pluginId,
        options: suggestion.options,
        fieldConfig: suggestion.fieldConfig,
        title: 'My query title',
        hoverHeader: false,
      });
      expect(getQueryRunnerFor(cell?.state.body)?.state.queries).toEqual([query]);
    });

    it('records the whole pick as a single undo step', async () => {
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const manager = buildManager(buildNarrativeCells(['a', 'b']));
      const history = attachHistory(manager);

      await manager.addCellFromSavedQuery(1, query, 'My query title');
      history.undo();

      expect(cellNames(manager)).toEqual(['a', 'b']);
      expect(history.state.canUndo).toBe(false);
    });

    it('still applies the query when no suggestion is found, falling back to the default viz', async () => {
      mockGetVizSuggestionForQuery.mockResolvedValue(undefined);
      const manager = buildManager(buildNarrativeCells(['a']));

      const cell = await manager.addCellFromSavedQuery(1, query);

      expect(cell?.state.body?.state.pluginId).toBe('timeseries');
      expect(getQueryRunnerFor(cell?.state.body)?.state.queries).toEqual([query]);
    });

    // No retry toast: the query still applies (asserted below), so a retry would add a second cell.
    it('still applies the query when the suggestion lookup fails, warning rather than erroring', async () => {
      mockGetVizSuggestionForQuery.mockRejectedValue(new Error('datasource unreachable'));
      const emit = jest.spyOn(appEvents, 'emit');
      const manager = buildManager(buildNarrativeCells(['a']));

      const cell = await manager.addCellFromSavedQuery(1, query);

      expect(getQueryRunnerFor(cell?.state.body)?.state.queries).toEqual([query]);
      expect(emit).toHaveBeenCalledWith(AppEvents.alertWarning, expect.anything());
      expect(emit).not.toHaveBeenCalledWith(AppEvents.alertError, expect.anything());
    });

    // Same clamp addCell applies, for the same trailing-slot reason.
    it('inserts before the trailing empty slot when the position offered is past it', async () => {
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const trailing = new NotebookCellItem({
        elementName: 'paragraph-1',
        source: 'user',
        content: { kind: 'Markdown', spec: { text: '' } },
      });
      const manager = buildManager([...buildNarrativeCells(['a', 'b']), trailing]);

      await manager.addCellFromSavedQuery(manager.state.cells.length, query);

      expect(cellNames(manager)).toEqual(['a', 'b', 'visualization-1', 'paragraph-1']);
    });

    // The id generator scans the scene, so an id claimed before the lookup would be handed out again.
    it('does not reuse a panel id taken by a visualization added during the suggestion lookup', async () => {
      let resolveSuggestion: (value: typeof suggestion) => void = () => {};
      mockGetVizSuggestionForQuery.mockReturnValue(new Promise((resolve) => (resolveSuggestion = resolve)));
      const manager = buildManager(buildNarrativeCells(['a']));

      const pending = manager.addCellFromSavedQuery(1, query);
      const added = manager.addCell('visualization', 0);
      resolveSuggestion(suggestion);
      const picked = await pending;

      expect(picked?.state.body?.state.key).toBeDefined();
      expect(picked?.state.body?.state.key).not.toBe(added?.state.body?.state.key);
    });

    it('reports the inserted block with where it came from', async () => {
      jest.spyOn(NotebookAnalytics, 'blockInserted').mockImplementation(() => {});
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const manager = buildManager(buildNarrativeCells(['a']));
      attachScene(manager).setState({ uid: 'nb-1' });

      await manager.addCellFromSavedQuery(1, query, undefined, 'plus_menu');

      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledWith('nb-1', 'visualization', 'plus_menu');
      jest.restoreAllMocks();
    });
  });

  describe('convertCellFromSavedQuery', () => {
    const query: DataQuery = { refId: 'A', datasource: { uid: 'test-ds' } };
    const suggestion = {
      pluginId: 'barchart',
      name: 'barchart',
      description: '',
      options: {},
      fieldConfig: { defaults: {}, overrides: [] },
      hash: '0',
      score: 100,
    };

    beforeEach(() => {
      mockGetVizSuggestionForQuery.mockReset();
    });

    it('converts the cell into a panel with the suggested viz type and the query', async () => {
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const trailing = new NotebookCellItem({
        elementName: 'paragraph-1',
        source: 'user',
        content: { kind: 'Markdown', spec: { text: '' } },
      });
      const manager = buildManager([...buildNarrativeCells(['a', 'b']), trailing]);

      await manager.convertCellFromSavedQuery(trailing, query);

      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-1']);
      expect(trailing.state.content).toBeUndefined();
      expect(trailing.state.body?.state.pluginId).toBe(suggestion.pluginId);
      expect(getQueryRunnerFor(trailing.state.body)?.state.queries).toEqual([query]);
    });

    it('records the conversion as a single undo step', async () => {
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const [a, b] = buildNarrativeCells(['a', 'b']);
      const manager = buildManager([a, b]);
      const history = attachHistory(manager);
      const before = b.state.content;

      await manager.convertCellFromSavedQuery(b, query);
      history.undo();

      expect(b.state.body).toBeUndefined();
      expect(b.state.content).toEqual(before);
      expect(history.state.canUndo).toBe(false);
    });

    it('leaves a cell deleted during the suggestion lookup alone', async () => {
      let resolveSuggestion: (value: typeof suggestion) => void = () => {};
      mockGetVizSuggestionForQuery.mockReturnValue(new Promise((resolve) => (resolveSuggestion = resolve)));
      const [a, b] = buildNarrativeCells(['a', 'b']);
      const manager = buildManager([a, b]);

      const pending = manager.convertCellFromSavedQuery(b, query);
      manager.setState({ cells: [a] });
      resolveSuggestion(suggestion);
      await pending;

      expect(b.state.body).toBeUndefined();
    });

    it('reports the converted block with where it came from', async () => {
      jest.spyOn(NotebookAnalytics, 'blockInserted').mockImplementation(() => {});
      mockGetVizSuggestionForQuery.mockResolvedValue(suggestion);
      const [a, b] = buildNarrativeCells(['a', 'b']);
      const manager = buildManager([a, b]);
      attachScene(manager).setState({ uid: 'nb-1' });

      await manager.convertCellFromSavedQuery(b, query, undefined, 'slash_menu');

      expect(NotebookAnalytics.blockInserted).toHaveBeenCalledWith('nb-1', 'visualization', 'slash_menu');
      jest.restoreAllMocks();
    });
  });

  describe('drag handles', () => {
    it('does not render drag handles outside edit mode', () => {
      const { container } = renderNotebook();

      expect(container.querySelectorAll(DRAG_HANDLE_SELECTOR)).toHaveLength(0);
    });

    // dragHandleProps sets role="button" but supplies no name, so the aria-label is what makes the
    // handle announceable at all. Three, not two: the trailing-invariant cell the bootstrap effect
    // appends after renderNotebook's two given cells is a real cell, with its own handle.
    it('renders a named drag handle per cell in edit mode', () => {
      renderNotebook(true);

      expect(screen.getAllByRole('button', { name: 'Drag to reorder' })).toHaveLength(3);
    });

    // The handle is a tab stop, which is what gives keyboard users the reorder for free — and the
    // reason the frame reveals controls on :focus-within as well as :hover.
    it('keeps the handle focusable', () => {
      const { container } = renderNotebook(true);

      const handle = container.querySelector<HTMLElement>(DRAG_HANDLE_SELECTOR)!;
      handle.focus();

      expect(handle).toHaveFocus();
    });
  });

  describe('moveCell', () => {
    function buildForMove() {
      return buildManager(buildNarrativeCells(['a', 'b', 'c']));
    }

    it('moves a cell down', () => {
      const manager = buildForMove();

      manager.moveCell(0, 2);

      expect(cellNames(manager)).toEqual(['b', 'c', 'a']);
    });

    it('moves a cell up', () => {
      const manager = buildForMove();

      manager.moveCell(2, 0);

      expect(cellNames(manager)).toEqual(['c', 'a', 'b']);
    });

    // The cell object itself moves, so a panel cell keeps its VizPanel and its already-fetched data.
    it('moves the cell object rather than a copy', () => {
      const manager = buildForMove();
      const [first] = manager.state.cells;

      manager.moveCell(0, 1);

      expect(manager.state.cells[1]).toBe(first);
    });

    // A mutated-in-place array would not notify subscribers, so the renderer would not update.
    it('replaces the cells array', () => {
      const manager = buildForMove();
      const before = manager.state.cells;

      manager.moveCell(0, 1);

      expect(manager.state.cells).not.toBe(before);
    });
  });

  // The one integration test for the dnd wiring. Real pointer drags are impractical in jsdom (every
  // getBoundingClientRect is zero), so this drives dnd's keyboard sensor and waits on its own aria-live
  // announcements between phases — the same approach as the dashboard sidebar list tests. It covers
  // Droppable/Draggable wiring, draggableId uniqueness and index correctness end to end.
  it('reorders the cells when a cell is dragged down one position', async () => {
    const { manager, container, findByText } = renderManager(buildManager(buildNarrativeCells(['a', 'b', 'c']), true));

    const handle = container.querySelectorAll<HTMLElement>(DRAG_HANDLE_SELECTOR)[0];
    handle.focus();

    fireEvent.keyDown(handle, { keyCode: 32 });
    await findByText(/you have lifted an item/i);

    fireEvent.keyDown(handle, { keyCode: 40 });
    await findByText(/you have moved the item/i);

    fireEvent.keyDown(handle, { keyCode: 32 });
    await findByText(/you have dropped the item/i);

    // Plus the trailing-invariant cell the bootstrap effect appends after 'c'.
    expect(cellNames(manager)).toEqual(['b', 'a', 'c', 'paragraph-1']);
  });

  describe('setTagsFromHeader', () => {
    /**
     * The header edits tags, the scene owns them, and the manager is the only thing between the two.
     * Both readers of that walk are exercised elsewhere by their own effects; this is the one that had
     * nothing on it, so a silent no-op here would have left tag editing dead with a green suite.
     */
    it('forwards the edit up to the scene, which owns the tags', () => {
      const manager = buildManager([]);
      const scene = attachScene(manager);

      manager.setTagsFromHeader(['latency', 'slo']);

      expect(scene.state.tags).toEqual(['latency', 'slo']);
    });

    // duplicate(), the deserializer and most of this file build a manager with no scene above it. The
    // edit has nowhere to go, and the manager must not write its own copy instead - the scene is the
    // single writer, and a second copy here is exactly the drift this arrangement exists to prevent.
    it('leaves a manager with no scene above it untouched', () => {
      const manager = buildManager([]);

      manager.setTagsFromHeader(['latency']);

      expect(manager.state.tags).toEqual(['incident', 'checkout']);
    });
  });

  describe('setTitleFromHeader', () => {
    // Same arrangement as the tags above, and the same hazard: nothing else walks up for the title, so
    // a silent no-op here would leave renaming dead with the suite still green.
    it('forwards the edit up to the scene, which owns the title', () => {
      const manager = buildManager([]);
      const scene = attachScene(manager);

      manager.setTitleFromHeader('Q3 latency regression');

      expect(scene.state.title).toBe('Q3 latency regression');
    });

    // The manager must not write its own copy when there is no scene to tell: the scene is the single
    // writer, and a second copy here is the drift this arrangement exists to prevent.
    it('leaves a manager with no scene above it untouched', () => {
      const manager = buildManager([]);

      manager.setTitleFromHeader('Q3 latency regression');

      expect(manager.state.title).toBe('My notebook');
    });
  });

  describe('editModeChanged', () => {
    // The scene owns the mode; this is the channel it uses to hand the flag down, so the cells can
    // react without the manager reaching back up to the scene.
    it('records the mode so the cells can read it', () => {
      const manager = new NotebookLayoutManager({ cells: [] });

      expect(manager.state.isEditing).toBeUndefined();

      manager.editModeChanged(true);
      expect(manager.state.isEditing).toBe(true);

      manager.editModeChanged(false);
      expect(manager.state.isEditing).toBe(false);
    });

    it('reaches a code cell, which stops being read only', async () => {
      const manager = new NotebookLayoutManager({
        cells: [
          new NotebookCellItem({
            elementName: 'query',
            source: 'user',
            content: { kind: 'Code', spec: { code: 'select 1', language: 'sql' } },
          }),
        ],
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      });

      render(<manager.Component model={manager} />);

      const editor = await screen.findByLabelText('Code');
      expect(editor).toHaveAttribute('readonly');

      // act: the renderer subscribes to the manager, so this re-renders the cell.
      act(() => manager.editModeChanged(true));

      expect(screen.getByLabelText('Code')).not.toHaveAttribute('readonly');
    });
  });

  describe('setCellContent', () => {
    const edited = { kind: 'Code' as const, spec: { code: 'select 2', language: 'sql' } };

    function codeCell(elementName: string) {
      return new NotebookCellItem({
        elementName,
        source: 'user',
        content: { kind: 'Code', spec: { code: 'select 1', language: 'sql' } },
      });
    }

    it('applies the content to the edited cell', () => {
      const cell = codeCell('query');
      const manager = new NotebookLayoutManager({ cells: [cell] });

      manager.setCellContent(cell, edited);

      expect(cell.state.content).toEqual(edited);
    });

    // Two layout items may legally reference one element. serialize() folds them back into a single
    // elements[name] entry where the last cell wins, so an edit that reached only the edited cell
    // would be silently discarded by an unedited duplicate that follows it.
    it('applies the content to every cell referencing the same element', () => {
      const first = codeCell('query');
      const second = codeCell('query');
      const manager = new NotebookLayoutManager({ cells: [first, second] });

      manager.setCellContent(first, edited);

      expect(second.state.content).toEqual(edited);
    });

    it('leaves cells referencing a different element alone', () => {
      const cell = codeCell('query');
      const other = codeCell('other-query');
      const manager = new NotebookLayoutManager({ cells: [cell, other] });

      manager.setCellContent(cell, edited);

      expect(other.state.content).toEqual({ kind: 'Code', spec: { code: 'select 1', language: 'sql' } });
    });

    // The manager binds this onto NotebookCellFrame, which forwards it to the cell renderer. Every
    // other case here calls the method directly, so without this one the whole chain could be
    // unwired and they would all still pass.
    it('is reached by typing into a rendered code cell', async () => {
      const cell = codeCell('query');
      const manager = new NotebookLayoutManager({
        cells: [cell],
        isEditing: true,
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      });

      const { user } = render(<manager.Component model={manager} />);

      const editor = await screen.findByLabelText('Code');
      await user.clear(editor);
      await user.type(editor, 'select 2');

      expect(cell.state.content).toEqual(edited);
    });

    it('does not give a panel cell narrative content', () => {
      const cell = codeCell('query');
      // A panel and a narrative cell should never share a name, but a panel must not sprout content
      // if they do — getElements branches on `panel` first, so it would corrupt the panel's element.
      const panel = new NotebookCellItem({ elementName: 'query', source: 'user' });
      const manager = new NotebookLayoutManager({ cells: [cell, panel] });

      manager.setCellContent(cell, edited);

      expect(panel.state.content).toBeUndefined();
    });

    it('coalesces rapid editor changes into one undo action', async () => {
      const first = codeCell('query');
      const second = codeCell('query');
      const manager = new NotebookLayoutManager({
        cells: [first, second],
        isEditing: true,
        $timeRange: new SceneTimeRange({ from: 'now-6h', to: 'now' }),
      });
      const history = attachHistory(manager);
      const { user } = render(<manager.Component model={manager} />);

      const editor = (await screen.findAllByLabelText('Code'))[0];
      await user.clear(editor);
      await user.type(editor, 'select 2');

      expect(history.state.canUndo).toBe(true);
      expect(history.state.undoLabel).toBe('Edit block');

      expect(first.state.content).toEqual(edited);
      expect(second.state.content).toEqual(edited);

      act(() => history.undo());
      expect(first.state.content).toEqual({ kind: 'Code', spec: { code: 'select 1', language: 'sql' } });
      expect(second.state.content).toEqual({ kind: 'Code', spec: { code: 'select 1', language: 'sql' } });
      expect(history.state.canRedo).toBe(true);

      act(() => history.redo());
      expect(first.state.content).toEqual(edited);
      expect(second.state.content).toEqual(edited);
    });

    it('drops an editor transaction that returns to its starting content', () => {
      const cell = codeCell('query');
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);

      manager.setCellContent(cell, edited);
      manager.setCellContent(cell, { kind: 'Code', spec: { code: 'select 1', language: 'sql' } });

      expect(history.state.canUndo).toBe(false);
    });

    // If the edit is not closed on the way out, typing after coming back is added to the old edit.
    it('closes a pending edit when the notebook is deactivated', () => {
      const cell = codeCell('query');
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);
      const deactivate = manager.activate();

      manager.setCellContent(cell, edited);
      deactivate();
      manager.setCellContent(cell, { kind: 'Code', spec: { code: 'select 3', language: 'sql' } });

      expect(history.state.canUndo).toBe(true);
      history.undo();
      expect(cell.state.content).toEqual(edited);
    });

    it('starts a new undo step after the coalescing window', () => {
      jest.useFakeTimers();
      try {
        const cell = codeCell('query');
        const manager = new NotebookLayoutManager({ cells: [cell] });
        const history = attachHistory(manager);

        manager.setCellContent(cell, edited);
        jest.advanceTimersByTime(801);
        manager.setCellContent(cell, { kind: 'Code', spec: { code: 'select 3', language: 'sql' } });

        history.undo();
        expect(cell.state.content).toEqual(edited);
        history.undo();
        expect(cell.state.content).toEqual({ kind: 'Code', spec: { code: 'select 1', language: 'sql' } });
      } finally {
        jest.useRealTimers();
      }
    });
  });

  describe('setCellQueries', () => {
    it('applies the queries to the cell’s own query runner', () => {
      const { cell, runner } = panelCell('query');
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const edited = [withExpr(runner.state.queries[0], 'up')];

      manager.setCellQueries(cell, edited);

      expect(runner.state.queries).toEqual(edited);
    });

    it('is a no-op for a cell with no query runner', () => {
      const narrative = new NotebookCellItem({
        elementName: 'text',
        source: 'user',
        content: { kind: 'Markdown', spec: { text: 'hi' } },
      });
      const manager = new NotebookLayoutManager({ cells: [narrative] });

      // Would throw if it tried to read a query runner off a cell that has none.
      expect(() => manager.setCellQueries(narrative, [])).not.toThrow();
    });

    it('coalesces rapid queries edits into one undo action', () => {
      const { cell, runner } = panelCell('query');
      const before = runner.state.queries;
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);

      manager.setCellQueries(cell, [withExpr(before[0], 'up')]);
      manager.setCellQueries(cell, [withExpr(before[0], 'up | limit 10')]);

      expect(history.state.canUndo).toBe(true);
      expect(history.state.undoLabel).toBe('Edit query');

      act(() => history.undo());
      expect(runner.state.queries).toEqual(before);
      expect(history.state.canRedo).toBe(true);

      act(() => history.redo());
      expect(runner.state.queries).toEqual([withExpr(before[0], 'up | limit 10')]);
    });

    it('drops a queries edit that returns to its starting value', () => {
      const { cell, runner } = panelCell('query');
      const before = runner.state.queries;
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);

      manager.setCellQueries(cell, [withExpr(before[0], 'up')]);
      manager.setCellQueries(cell, before);

      expect(history.state.canUndo).toBe(false);
    });

    it('closes a pending queries edit when the notebook is deactivated', () => {
      const { cell, runner } = panelCell('query');
      const before = runner.state.queries;
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);
      const deactivate = manager.activate();

      manager.setCellQueries(cell, [withExpr(before[0], 'up')]);
      deactivate();
      manager.setCellQueries(cell, [withExpr(before[0], 'up | limit 5')]);

      expect(history.state.canUndo).toBe(true);
      history.undo();
      expect(runner.state.queries).toEqual([withExpr(before[0], 'up')]);
    });

    it('starts a new undo step after the coalescing window', () => {
      jest.useFakeTimers();
      try {
        const { cell, runner } = panelCell('query');
        const before = runner.state.queries;
        const manager = new NotebookLayoutManager({ cells: [cell] });
        const history = attachHistory(manager);

        manager.setCellQueries(cell, [withExpr(before[0], 'up')]);
        jest.advanceTimersByTime(801);
        manager.setCellQueries(cell, [withExpr(before[0], 'up | limit 5')]);

        history.undo();
        expect(runner.state.queries).toEqual([withExpr(before[0], 'up')]);
        history.undo();
        expect(runner.state.queries).toEqual(before);
      } finally {
        jest.useRealTimers();
      }
    });

    it('is flushed by a discrete action, as its own independent undo step', () => {
      const { cell, runner } = panelCell('query');
      const before = runner.state.queries;
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);

      manager.setCellQueries(cell, [withExpr(before[0], 'up')]);
      manager.addCell('code', 1);

      expect(history.state.undoLabel).toBe('Add block');
      history.undo();
      expect(cellNames(manager)).toEqual(['query']);
      expect(history.state.undoLabel).toBe('Edit query');

      history.undo();
      expect(runner.state.queries).toEqual(before);
    });
  });

  describe('runQueryEdit', () => {
    it('records a discrete, correctly labeled undo step', () => {
      const { cell, runner } = panelCell('query');
      const before = runner.state.queries;
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);
      const added = [...before, { ...before[0], refId: 'B' }];

      manager.runQueryEdit(cell, 'Add query', added);

      expect(runner.state.queries).toEqual(added);
      expect(history.state.undoLabel).toBe('Add query');

      act(() => history.undo());
      expect(runner.state.queries).toEqual(before);

      act(() => history.redo());
      expect(runner.state.queries).toEqual(added);
    });

    it('is a no-op when the queries are unchanged', () => {
      const { cell, runner } = panelCell('query');
      const manager = new NotebookLayoutManager({ cells: [cell] });
      const history = attachHistory(manager);

      manager.runQueryEdit(cell, 'Remove query', runner.state.queries);

      expect(history.state.canUndo).toBe(false);
    });
  });

  describe('setCellTimeRange', () => {
    it('applies directly, with no undo entry, while only viewing', () => {
      const { cell, runner } = panelCell('latency');
      const runQueries = jest.spyOn(runner, 'runQueries').mockImplementation(() => {});
      const manager = new NotebookLayoutManager({ cells: [cell], isEditing: false });
      const history = attachHistory(manager);

      manager.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });

      expect(cell.state.$timeRange?.state.from).toBe('now-24h');
      expect(history.state.canUndo).toBe(false);
      expect(runQueries).toHaveBeenCalledTimes(1);
    });

    it('records a discrete, correctly labeled undo step while editing', () => {
      const { cell, runner } = panelCell('latency');
      const runQueries = jest.spyOn(runner, 'runQueries').mockImplementation(() => {});
      const manager = new NotebookLayoutManager({ cells: [cell], isEditing: true });
      const history = attachHistory(manager);

      manager.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });

      expect(cell.state.$timeRange?.state.from).toBe('now-24h');
      expect(history.state.undoLabel).toBe('Set panel time range');
      expect(runQueries).toHaveBeenCalledTimes(1);

      act(() => history.undo());
      expect(cell.state.$timeRange).toBeUndefined();
      expect(runQueries).toHaveBeenCalledTimes(2);

      act(() => history.redo());
      expect(cell.state.$timeRange?.state.from).toBe('now-24h');
      expect(runQueries).toHaveBeenCalledTimes(3);
    });

    it('clears the override, labeled as reverting to the notebook time, while editing', () => {
      const { cell } = panelCell('latency');
      cell.setState({ $timeRange: new SceneTimeRange({ from: 'now-24h', to: 'now' }) });
      const manager = new NotebookLayoutManager({ cells: [cell], isEditing: true });
      const history = attachHistory(manager);

      manager.setCellTimeRange(cell, undefined);

      expect(cell.state.$timeRange).toBeUndefined();
      expect(history.state.undoLabel).toBe('Use notebook time range');

      act(() => history.undo());
      expect(cell.state.$timeRange?.state.from).toBe('now-24h');
    });

    it("clears a panel's own carried-over override so the new cell range is not shadowed", () => {
      const { cell, panel } = panelCellWithOwnTimeOverride('latency', '2h');
      const manager = new NotebookLayoutManager({ cells: [cell], isEditing: false });
      attachHistory(manager);
      expect(sceneGraph.getTimeRange(panel)).toBe(panel.state.$timeRange);

      manager.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });

      expect(panel.state.$timeRange).toBeUndefined();
      expect(sceneGraph.getTimeRange(panel).state.from).toBe('now-24h');
    });

    it("restores a panel's own carried-over override on undo", () => {
      const { cell, panel } = panelCellWithOwnTimeOverride('latency', '2h');
      const manager = new NotebookLayoutManager({ cells: [cell], isEditing: true });
      const history = attachHistory(manager);
      const originalPanelTimeRange = panel.state.$timeRange;

      manager.setCellTimeRange(cell, { from: 'now-24h', to: 'now' });
      act(() => history.undo());

      expect(panel.state.$timeRange).toBe(originalPanelTimeRange);
    });

    it("also clears a panel's own carried-over override when resetting to the notebook time", () => {
      const { cell, panel } = panelCellWithOwnTimeOverride('latency', '2h');
      const manager = new NotebookLayoutManager({ cells: [cell], isEditing: false });
      attachHistory(manager);

      manager.setCellTimeRange(cell, undefined);

      expect(panel.state.$timeRange).toBeUndefined();
    });
  });

  // The session counts by the kind each action carries, so these tests pin that mapping.
  // End to end on purpose: a real layout action, through the real history, into the real tracker.
  describe('what an edit session counts', () => {
    function withSession(cells: NotebookCellItem[]) {
      const manager = buildManager(cells);
      const scene = attachScene(manager);
      scene.editSession.start();
      return { manager, session: scene.editSession };
    }

    it('counts an inserted cell as an add', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a']));

      manager.addCell('code', 1);

      expect(session.end()).toMatchObject({ cellsAdded: 1, cellsRemoved: 0, cellsMoved: 0 });
    });

    it('counts a split and a duplicate as adds too, since each one leaves a new cell behind', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a', 'b']));

      manager.insertCellAfter(manager.state.cells[0]);
      manager.duplicateCell(manager.state.cells[0]);

      expect(session.end()).toMatchObject({ cellsAdded: 2, cellsRemoved: 0, cellsMoved: 0 });
    });

    it('counts a deleted cell as a removal', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a', 'b']));

      manager.removeCell(manager.state.cells[0]);

      expect(session.end()).toMatchObject({ cellsAdded: 0, cellsRemoved: 1, cellsMoved: 0 });
    });

    it('counts a reordered cell as a move', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a', 'b', 'c']));

      manager.moveCell(0, 2);

      expect(session.end()).toMatchObject({ cellsAdded: 0, cellsRemoved: 0, cellsMoved: 1 });
    });

    // The "/" menu's Visualization pick. It records an "Add block" action so undo puts the markdown
    // back, but the cell was already there and nothing new went in.
    it('does not count converting an existing cell to a panel as an add', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a']));

      manager.convertCell(manager.state.cells[0], 'visualization');

      expect(session.end()).toMatchObject({ cellsAdded: 0, editCount: 1 });
    });

    it('counts a content edit as neither', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a']));

      manager.setCellContent(manager.state.cells[0], { kind: 'Markdown', spec: { text: 'rewritten' } });

      expect(session.end()).toMatchObject({ cellsAdded: 0, cellsRemoved: 0, cellsMoved: 0, editCount: 1 });
    });

    // The trailing empty block is bookkeeping, and bypasses the history altogether.
    it('counts nothing when the trailing empty block is appended', () => {
      const { manager, session } = withSession(buildNarrativeCells(['a']));

      manager.appendSystemCell(manager.state.cells.length);

      expect(session.end()).toMatchObject({ cellsAdded: 0, editCount: 0 });
    });
  });

  describe('edit history', () => {
    function withHistory(cells: NotebookCellItem[]) {
      const manager = buildManager(cells);
      return { manager, history: attachHistory(manager) };
    }

    it('coalesces a panel rename and keeps linked cells in sync through undo and redo', () => {
      const first = panelCell('shared').cell;
      const second = panelCell('shared').cell;
      const originalTitle = first.state.body!.state.title;
      const { manager, history } = withHistory([first, second]);

      manager.setPanelTitle(first, 'Latency');
      manager.setPanelTitle(first, 'p95 latency');

      expect(first.state.body?.state.title).toBe('p95 latency');
      expect(second.state.body?.state.title).toBe('p95 latency');
      expect(first.state.body?.state.hoverHeader).toBe(false);
      expect(history.state.undoLabel).toBe('Rename panel');

      history.undo();
      expect(first.state.body?.state.title).toBe(originalTitle);
      expect(second.state.body?.state.title).toBe(originalTitle);
      expect(first.state.body?.state.hoverHeader).toBe(!originalTitle);

      history.redo();
      expect(first.state.body?.state.title).toBe('p95 latency');
      expect(second.state.body?.state.title).toBe('p95 latency');
    });

    it('keeps the panel header visible for a time override when the title is cleared', () => {
      const { cell } = panelCell('timed');
      const { manager } = withHistory([cell]);
      const panel = cell.state.body!;
      panel.setState({ $timeRange: new PanelTimeRange({ timeFrom: 'now-1h' }) });

      manager.setPanelTitle(cell, 'Latency');
      manager.setPanelTitle(cell, '');

      expect(panel.state.hoverHeader).toBe(false);
    });

    it('undoes and redoes a visualization suggestion', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const originalPluginId = panel.state.pluginId;
      const { manager, history } = withHistory([cell]);

      await manager.changePanelVisualization(cell, {
        name: 'Table',
        pluginId: 'table',
        hash: 'table',
        options: { showHeader: true },
      });

      expect(panel.state.pluginId).toBe('table');
      expect(history.state.undoLabel).toBe('Change visualization');

      history.undo();
      await waitFor(() => expect(panel.state.pluginId).toBe(originalPluginId));

      history.redo();
      await waitFor(() => expect(panel.state.pluginId).toBe('table'));
      expect(panel.state.options).toMatchObject({ showHeader: true });
    });

    it.each(['undo', 'redo'] as const)('does not roll back a successful %s when autosave throws', async (direction) => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const originalPluginId = panel.state.pluginId;
      const { manager, history } = withHistory([cell]);
      await manager.changePanelVisualization(cell, { name: 'Table', pluginId: 'table', hash: 'table' });
      if (direction === 'redo') {
        history.undo();
        await manager.whenVizChangesSettled();
      }
      const markEdited = jest.spyOn(sceneGraph.getAncestor(manager, NotebookScene).autosave, 'markVisualizationEdited');
      markEdited.mockImplementationOnce(() => {
        throw new Error('Autosave failed');
      });
      const notify = jest.spyOn(appEvents, 'emit');

      history[direction]();
      await manager.whenVizChangesSettled();

      expect(markEdited).toHaveBeenCalled();
      expect(panel.state.pluginId).toBe(direction === 'undo' ? originalPluginId : 'table');
      expect(history.state.canRedo).toBe(direction === 'undo');
      expect(history.state.canUndo).toBe(direction === 'redo');
      expect(notify).not.toHaveBeenCalledWith(AppEvents.alertError, expect.anything());
      markEdited.mockRestore();
      notify.mockRestore();
    });

    it.each(['stat', 'gauge'])('preserves explicit %s suggestion options after plugin migration', async (pluginId) => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      panel.setState({ options: { reduceOptions: { values: false, calcs: ['lastNotNull'] } } });
      const { manager } = withHistory([cell]);
      const options = { reduceOptions: { values: true, calcs: [] } };

      await manager.changePanelVisualization(cell, { name: pluginId, pluginId, hash: pluginId, options });

      expect(panel.state.options).toMatchObject({ reduceOptions: { values: true, calcs: [] } });
      expect(options).toEqual({ reduceOptions: { values: true, calcs: [] } });
    });

    it('restores Stat aggregation exactly through visualization undo and redo', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      panel.setState({ pluginId: 'stat', options: { reduceOptions: { values: false, calcs: ['sum'] } } });
      const { manager, history } = withHistory([cell]);

      await manager.changePanelVisualization(cell, {
        name: 'Pie chart',
        pluginId: 'piechart',
        hash: 'piechart',
        options: { reduceOptions: { values: false, calcs: ['lastNotNull'] } },
      });
      history.undo();
      await manager.whenVizChangesSettled();

      expect(panel.state.pluginId).toBe('stat');
      expect(panel.state.options).toMatchObject({ reduceOptions: { values: false, calcs: ['sum'] } });

      history.redo();
      await manager.whenVizChangesSettled();
      expect(panel.state.pluginId).toBe('piechart');
      expect(panel.state.options).toMatchObject({ reduceOptions: { values: false, calcs: ['lastNotNull'] } });
    });

    it('keeps standard field overrides when changing visualization', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const { manager } = withHistory([cell]);
      panel.setState({
        fieldConfig: {
          defaults: { unit: 'ms', custom: { drawStyle: 'line' } },
          overrides: [
            {
              matcher: { id: 'byName', options: 'latency' },
              properties: [
                { id: 'unit', value: 's' },
                { id: 'custom.drawStyle', value: 'bars' },
              ],
            },
          ],
        },
      });
      const changePluginType = jest.spyOn(panel, 'changePluginType');

      await manager.changePanelVisualization(cell, {
        name: 'Table',
        pluginId: 'table',
        hash: 'table',
        fieldConfig: { defaults: { unit: 'short' }, overrides: [] },
      });

      expect(changePluginType).toHaveBeenCalledWith('table', undefined, {
        defaults: { unit: 'short' },
        overrides: [
          {
            matcher: { id: 'byName', options: 'latency' },
            properties: [{ id: 'unit', value: 's' }],
          },
        ],
      });
    });

    it.each(['undo', 'redo'] as const)(
      'rolls back a failed visualization %s and removes only that history step',
      async (direction) => {
        const { cell } = panelCell('viz');
        const panel = cell.state.body!;
        const { manager, history } = withHistory([cell]);
        const notify = jest.spyOn(appEvents, 'emit');
        await manager.changePanelVisualization(cell, { name: 'Table', pluginId: 'table', hash: 'table' });
        if (direction === 'redo') {
          history.undo();
          await manager.whenVizChangesSettled();
        }
        const previous = {
          pluginId: panel.state.pluginId,
          options: structuredClone(panel.state.options),
          fieldConfig: structuredClone(panel.state.fieldConfig),
        };
        const changePluginType = panel.changePluginType.bind(panel);
        jest.spyOn(panel, 'changePluginType').mockImplementationOnce(async (...args) => {
          await changePluginType(...args);
          throw new Error('Cannot migrate visualization');
        });

        history[direction]();
        manager.setPanelTitle(cell, 'Later title edit');
        await manager.whenVizChangesSettled();

        expect(panel.state).toMatchObject(previous);
        expect(history.state.undoLabel).toBe('Rename panel');
        expect(notify).toHaveBeenCalledWith(AppEvents.alertError, [
          'Could not restore visualization. Try selecting the visualization again.',
        ]);
        history.undo();
        expect(panel.state.title).not.toBe('Later title edit');
        expect(history.state.canUndo).toBe(false);
        expect(history.state.canRedo).toBe(true);
      }
    );

    it('cancels queued replay of a failed visualization action', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const { manager, history } = withHistory([cell]);
      await manager.changePanelVisualization(cell, { name: 'Table', pluginId: 'table', hash: 'table' });
      const changePluginType = panel.changePluginType.bind(panel);
      const change = jest.spyOn(panel, 'changePluginType').mockImplementationOnce(async (...args) => {
        await changePluginType(...args);
        throw new Error('Cannot migrate visualization');
      });

      history.undo();
      history.redo();
      history.undo();
      await manager.whenVizChangesSettled();

      expect(panel.state.pluginId).toBe('table');
      expect(change).toHaveBeenCalledTimes(2);
      expect(history.state).toMatchObject({ canUndo: false, canRedo: false });
    });

    it('waits for all linked panels before rolling back a failed undo', async () => {
      const first = panelCell('shared').cell;
      const second = panelCell('shared').cell;
      const firstPanel = first.state.body!;
      const secondPanel = second.state.body!;
      const { manager, history } = withHistory([first, second]);
      await manager.changePanelVisualization(first, { name: 'Table', pluginId: 'table', hash: 'table' });
      const changeFirst = firstPanel.changePluginType.bind(firstPanel);
      const changeSecond = secondPanel.changePluginType.bind(secondPanel);
      let finishSecond!: () => void;
      const secondBlocked = new Promise<void>((resolve) => {
        finishSecond = resolve;
      });
      jest.spyOn(firstPanel, 'changePluginType').mockImplementationOnce(async (...args) => {
        await changeFirst(...args);
        throw new Error('Cannot migrate visualization');
      });
      const secondChange = jest.spyOn(secondPanel, 'changePluginType').mockImplementationOnce(async (...args) => {
        await secondBlocked;
        await changeSecond(...args);
      });

      history.undo();
      await waitFor(() => expect(secondChange).toHaveBeenCalledTimes(1));
      expect(manager.hasPendingVizChanges()).toBe(true);
      finishSecond();
      await manager.whenVizChangesSettled();

      expect(firstPanel.state.pluginId).toBe('table');
      expect(secondPanel.state.pluginId).toBe('table');
      expect(history.state).toMatchObject({ canUndo: false, canRedo: false });
    });

    it('removes a failed visualization change after a newer edit', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const { manager, history } = withHistory([cell]);
      let rejectChange!: (error: Error) => void;
      jest.spyOn(panel, 'changePluginType').mockImplementation(
        () =>
          new Promise<void>((_, reject) => {
            rejectChange = reject;
          })
      );

      const change = manager.changePanelVisualization(cell, {
        name: 'Table',
        pluginId: 'table',
        hash: 'table',
      });
      await waitFor(() => expect(rejectChange).toBeDefined());
      manager.setPanelTitle(cell, 'Latency');
      rejectChange(new Error('plugin failed to load'));
      await expect(change).rejects.toThrow('plugin failed to load');

      expect(history.state.undoLabel).toBe('Rename panel');
      history.undo();
      expect(panel.state.title).not.toBe('Latency');
      expect(history.undo()).toBe(false);
    });

    it('restores all linked panels after a delayed visualization change fails', async () => {
      const first = panelCell('shared').cell;
      const second = panelCell('shared').cell;
      const firstPanel = first.state.body!;
      const secondPanel = second.state.body!;
      const originalPluginId = firstPanel.state.pluginId;
      const { manager, history } = withHistory([first, second]);
      let finishSecond!: () => void;
      const pluginLoaded = new Promise<void>((resolve) => {
        finishSecond = resolve;
      });
      const changeFirst = firstPanel.changePluginType.bind(firstPanel);
      const changeSecond = secondPanel.changePluginType.bind(secondPanel);
      jest.spyOn(firstPanel, 'changePluginType').mockImplementation(async (pluginId, options, fieldConfig) => {
        await changeFirst(pluginId, options, fieldConfig);
        if (pluginId === 'table') {
          throw new Error('Cannot migrate visualization');
        }
      });
      jest.spyOn(secondPanel, 'changePluginType').mockImplementation(async (pluginId, options, fieldConfig) => {
        if (pluginId === 'table') {
          await pluginLoaded;
        }
        await changeSecond(pluginId, options, fieldConfig);
      });

      const change = manager.changePanelVisualization(first, { name: 'Table', pluginId: 'table', hash: 'table' });
      const failure = expect(change).rejects.toThrow('Cannot migrate visualization');
      await waitFor(() => expect(firstPanel.state.pluginId).toBe('table'));
      manager.setPanelTitle(first, 'Updated latency');
      finishSecond();
      await failure;

      expect(firstPanel.state.pluginId).toBe(originalPluginId);
      expect(secondPanel.state.pluginId).toBe(originalPluginId);
      expect(firstPanel.state.title).toBe('Updated latency');
      expect(secondPanel.state.title).toBe('Updated latency');
      expect(history.state.undoLabel).toBe('Rename panel');
      history.undo();
      expect(firstPanel.state.title).not.toBe('Updated latency');
      expect(history.undo()).toBe(false);
    });

    it('keeps visualization and title edits in the order they started', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const originalPluginId = panel.state.pluginId;
      const { manager, history } = withHistory([cell]);
      let finishChange!: () => void;
      const pluginLoaded = new Promise<void>((resolve) => {
        finishChange = resolve;
      });
      const changePluginType = panel.changePluginType.bind(panel);
      jest.spyOn(panel, 'changePluginType').mockImplementation(async (pluginId, options, fieldConfig) => {
        if (pluginId === 'table') {
          await pluginLoaded;
        }
        await changePluginType(pluginId, options, fieldConfig);
      });

      const change = manager.changePanelVisualization(cell, {
        name: 'Table',
        pluginId: 'table',
        hash: 'table',
        options: { showHeader: true },
      });
      manager.setPanelTitle(cell, 'Latency');
      finishChange();
      await change;

      expect(history.state.undoLabel).toBe('Rename panel');
      history.undo();
      expect(panel.state.title).not.toBe('Latency');
      history.undo();
      await waitFor(() => expect(panel.state.pluginId).toBe(originalPluginId));
    });

    it('queues undo and redo while a visualization is still loading', async () => {
      const { cell } = panelCell('viz');
      const panel = cell.state.body!;
      const { manager, history } = withHistory([cell]);
      let finishChange!: () => void;
      const pluginLoaded = new Promise<void>((resolve) => {
        finishChange = resolve;
      });
      const changePluginType = panel.changePluginType.bind(panel);
      jest.spyOn(panel, 'changePluginType').mockImplementation(async (pluginId, options, fieldConfig) => {
        if (pluginId === 'table') {
          await pluginLoaded;
        }
        await changePluginType(pluginId, options, fieldConfig);
      });

      const change = manager.changePanelVisualization(cell, {
        name: 'Table',
        pluginId: 'table',
        hash: 'table',
        options: { showHeader: true },
      });
      history.undo();
      history.redo();
      finishChange();
      await change;

      await waitFor(() => expect(panel.state.pluginId).toBe('table'));
      expect(history.state.undoLabel).toBe('Change visualization');
    });

    it('undoes and redoes adding a block', () => {
      const { manager, history } = withHistory(buildNarrativeCells(['a']));

      const added = manager.addCell('code', 1);
      expect(cellNames(manager)).toEqual(['a', added?.state.elementName]);

      history.undo();
      expect(cellNames(manager)).toEqual(['a']);

      history.redo();
      expect(manager.state.cells[1]).toBe(added);
    });

    // Inserting past the trailing empty slot offers index === cells.length. Converting that
    // slot in place (convertCell) used to skip executeEdit: Paragraph only called appendSystemCell
    // (off the stack, so Undo did nothing) and Heading/Code landed as an "Edit block" that restored
    // empty markdown instead of removing the added block.
    it.each([
      {
        type: 'paragraph' as const,
        addedName: 'paragraph-2',
        content: { kind: 'Markdown' as const, spec: { text: '' } },
      },
      {
        type: 'heading' as const,
        addedName: 'heading-1',
        content: { kind: 'Markdown' as const, spec: { text: '# ' } },
      },
      {
        type: 'code' as const,
        addedName: 'code-1',
        content: { kind: 'Code' as const, spec: { language: '', code: '' } },
      },
    ])('undoes a $type block added past the trailing empty slot as Add block', ({ type, addedName, content }) => {
      const cells = [
        ...buildNarrativeCells(['a', 'b']),
        new NotebookCellItem({
          elementName: 'paragraph-1',
          source: 'user',
          content: { kind: 'Markdown', spec: { text: '' } },
        }),
      ];
      const { manager, history } = withHistory(cells);

      const added = manager.addCell(type, cells.length);

      expect(history.state.undoLabel).toBe('Add block');
      expect(cellNames(manager)).toEqual(['a', 'b', addedName, 'paragraph-1']);
      expect(added?.state.content).toEqual(content);

      history.undo();
      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-1']);
      expect(manager.state.cells[2].state.content).toEqual({ kind: 'Markdown', spec: { text: '' } });

      history.redo();
      expect(manager.state.cells[2]).toBe(added);
      expect(cellNames(manager)).toEqual(['a', 'b', addedName, 'paragraph-1']);
    });

    // Visualization builds a body (VizPanel), not content — kept separate from the it.each above,
    // which asserts on `added?.state.content`, a shape Visualization's own cell never has.
    it('undoes and redoes adding a visualization block', () => {
      const { manager, history } = withHistory(buildNarrativeCells(['a']));

      const added = manager.addCell('visualization', 1);

      expect(history.state.undoLabel).toBe('Add block');
      expect(added?.state.content).toBeUndefined();
      expect(added?.state.body?.state.pluginId).toBe('timeseries');

      history.undo();
      expect(cellNames(manager)).toEqual(['a']);

      history.redo();
      expect(manager.state.cells[1]).toBe(added);
    });

    // Enter's "split into a new block" gesture. Undoing only removes the split-off cell here — the
    // original cell's own text truncation is a separate, earlier "Edit block" step (see setCellContent),
    // the same way duplicateCell's insert is its own step distinct from any edit before it.
    it('undoes and redoes a split (insertCellAfter)', () => {
      const cells = buildNarrativeCells(['a']);
      const { manager, history } = withHistory(cells);

      const created = manager.insertCellAfter(cells[0]);
      expect(cellNames(manager)).toEqual(['a', created?.state.elementName]);

      history.undo();
      expect(cellNames(manager)).toEqual(['a']);

      history.redo();
      expect(manager.state.cells[1]).toBe(created);
    });

    it('undoes and redoes a move', () => {
      const { manager, history } = withHistory(buildNarrativeCells(['a', 'b', 'c']));

      manager.moveCell(0, 2);
      expect(cellNames(manager)).toEqual(['b', 'c', 'a']);

      history.undo();
      expect(cellNames(manager)).toEqual(['a', 'b', 'c']);

      history.redo();
      expect(cellNames(manager)).toEqual(['b', 'c', 'a']);
    });

    it('restores the same cell after delete', () => {
      const cells = buildNarrativeCells(['a', 'b']);
      const { manager, history } = withHistory(cells);

      manager.removeCell(cells[0]);
      expect(cellNames(manager)).toEqual(['b']);

      history.undo();
      expect(manager.state.cells[0]).toBe(cells[0]);

      history.redo();
      expect(cellNames(manager)).toEqual(['b']);
    });

    it('removes the exact duplicate on undo', () => {
      const cells = buildNarrativeCells(['a']);
      const { manager, history } = withHistory(cells);

      manager.duplicateCell(cells[0]);
      const duplicate = manager.state.cells[1];

      history.undo();
      expect(manager.state.cells).toEqual(cells);

      history.redo();
      expect(manager.state.cells[1]).toBe(duplicate);
    });
  });

  /**
   * Editing keeps an empty block at the bottom ready to type in. It belongs to the editor, not to the
   * notebook, so it must not reach the saved document.
   */
  describe("serialize() and the editor's trailing empty block", () => {
    const empty = { kind: 'Markdown' as const, spec: { text: '' } };
    const written = { kind: 'Markdown' as const, spec: { text: 'Hello' } };

    function managerWith(...contents: Array<typeof empty | undefined>) {
      return new NotebookLayoutManager({
        cells: contents.map(
          (content, i) => new NotebookCellItem({ elementName: `md${i + 1}`, source: 'user', content })
        ),
      });
    }

    function names(manager: NotebookLayoutManager) {
      return manager.serialize().spec.cells.map((cell) => cell.spec.element.name);
    }

    it('leaves out a trailing empty block', () => {
      expect(names(managerWith(written, empty))).toEqual(['md1']);
    });

    it('keeps an empty block that somebody left in the middle', () => {
      expect(names(managerWith(written, empty, written))).toEqual(['md1', 'md2', 'md3']);
    });

    // Only the last one. Two in a row means the one before it was left there deliberately.
    it('leaves out only the last of two trailing empty blocks', () => {
      expect(names(managerWith(written, empty, empty))).toEqual(['md1', 'md2']);
    });

    it('keeps a trailing cell that holds no content at all, which is not an empty block', () => {
      expect(names(managerWith(written, undefined))).toEqual(['md1', 'md2']);
    });

    it('serializes an empty layout when the block is the only cell', () => {
      expect(names(managerWith(empty))).toEqual([]);
    });

    // Two in a row usually means the first was left there on purpose, but not when there is no real
    // content anywhere: clearing or undoing what was typed leaves exactly that, and it is still blank.
    it('serializes an empty layout when every block is empty, not just the trailing one', () => {
      expect(names(managerWith(empty, empty))).toEqual([]);
    });
  });

  it('serializes to the notebook layout kind, not a dashboard layout kind', () => {
    const manager = new NotebookLayoutManager({
      cells: [new NotebookCellItem({ elementName: 'md1', source: 'assistant' })],
    });

    // The annotation carries the real check: serialize() is typed as the notebook's own kind, so
    // widening it back to the dashboard layout union fails `pnpm typecheck`. It does not fail this
    // test run, since jest strips the types.
    const result: NotebookLayoutKind = manager.serialize();

    expect(result.kind).toBe('NotebookLayout');
  });

  describe('duplicate', () => {
    function buildManager() {
      return new NotebookLayoutManager({
        cells: [
          new NotebookCellItem({
            elementName: 'md1',
            source: 'assistant',
            content: { kind: 'Markdown', spec: { text: 'Hello' } },
          }),
          new NotebookCellItem({
            elementName: 'latency',
            source: 'user',
            body: new VizPanel({ key: 'panel-1', pluginId: 'timeseries' }),
          }),
          new NotebookCellItem({
            elementName: 'errors',
            source: 'user',
            body: new VizPanel({ key: 'panel-2', pluginId: 'timeseries' }),
          }),
        ],
      });
    }

    it('rekeys the cloned panels from the generator', () => {
      let next = 41;

      const clone = buildManager().duplicate(() => next++);

      expect(clone.getVizPanels().map((panel) => panel.state.key)).toEqual(['panel-41', 'panel-42']);
    });

    // Without a generator the manager seeds one off its own max id, so a duplicate never reuses the
    // originals' keys.
    it('rekeys past the existing ids when no generator is given', () => {
      const manager = buildManager();

      const clone = manager.duplicate();

      expect(clone.getVizPanels().map((panel) => panel.state.key)).toEqual(['panel-3', 'panel-4']);
      expect(manager.getVizPanels().map((panel) => panel.state.key)).toEqual(['panel-1', 'panel-2']);
    });

    it('clones narrative cells unchanged', () => {
      const manager = buildManager();
      const original = manager.state.cells[0];

      const clone = manager.duplicate();

      expect(clone.state.cells).toHaveLength(3);
      expect(clone.state.cells[0].state.body).toBeUndefined();
      expect(clone.state.cells[0].state.content).toEqual({ kind: 'Markdown', spec: { text: 'Hello' } });
      expect(clone.state.cells[0].state.content).not.toBe(original.state.content);
    });

    it("clones each cell's own time range independently", () => {
      const manager = buildManager();
      manager.state.cells[1].setState({ $timeRange: new SceneTimeRange({ from: 'now-24h', to: 'now' }) });

      const clone = manager.duplicate();

      expect(clone.state.cells[1].state.$timeRange?.state.from).toBe('now-24h');
      expect(clone.state.cells[1].state.$timeRange).not.toBe(manager.state.cells[1].state.$timeRange);
    });
  });

  // A Markdown/Code cell's own boundary-aware ArrowUp/Down keymap lives inside a real CodeMirror
  // keymap, which — same as onAdvance/Enter above — this file's mocked InternalCodeMirrorEditor never
  // actually runs (see navigationKeymap's own dedicated test in focusExtension.test.ts for that
  // part). A Collapsed cell has no editor at all, so its own frame is what ArrowUp/Down reaches
  // instead — real DOM/React the whole way, and so exercised here for the manager's own resolution
  // of "which cell is next" and the resulting focus grant.
  describe('arrow-key navigation between cells', () => {
    function collapsedFrame() {
      return screen.getByText('hidden-panel').closest('[tabindex]') as HTMLElement;
    }

    it('moves focus down from a collapsed cell into the markdown cell after it', async () => {
      const cells = [
        new NotebookCellItem({ elementName: 'hidden-panel', source: 'user', collapsed: true }),
        new NotebookCellItem({
          elementName: 'md1',
          source: 'user',
          content: { kind: 'Markdown', spec: { text: 'Hello' } },
        }),
      ];
      renderManager(buildManager(cells, true));

      const frame = collapsedFrame();
      frame.focus();
      fireEvent.keyDown(frame, { key: 'ArrowDown' });

      // The trailing-empty-cell invariant adds its own second markdown cell once "Hello" lands, so
      // more than one "Markdown" editor exists by now — the focused one is the one that matters.
      await waitFor(() => {
        const editors = screen.getAllByLabelText('Markdown');
        expect(editors.some((editor) => editor === document.activeElement)).toBe(true);
      });
      expect(screen.getByDisplayValue('Hello')).toHaveFocus();
    });

    it('does nothing pressing ArrowUp on the first cell — no wraparound', () => {
      const cells = [
        new NotebookCellItem({ elementName: 'hidden-panel', source: 'user', collapsed: true }),
        new NotebookCellItem({
          elementName: 'md1',
          source: 'user',
          content: { kind: 'Markdown', spec: { text: 'Hello' } },
        }),
      ];
      renderManager(buildManager(cells, true));

      const frame = collapsedFrame();
      frame.focus();
      fireEvent.keyDown(frame, { key: 'ArrowUp' });

      expect(frame).toHaveFocus();
    });

    // The rest of every other control on this frame (drag handle, actions bar, the add-block
    // button) is edit-mode-only too — arrow-key navigation follows the same rule rather than being
    // a special case, which is also why the frame is not even a tab stop outside edit mode.
    it('does not respond to arrow keys outside edit mode', () => {
      const cells = [
        new NotebookCellItem({ elementName: 'hidden-panel', source: 'user', collapsed: true }),
        new NotebookCellItem({
          elementName: 'md1',
          source: 'user',
          content: { kind: 'Markdown', spec: { text: 'Hello' } },
        }),
      ];
      renderManager(buildManager(cells, false));

      expect(screen.getByText('hidden-panel').closest('[tabindex]')).toBeNull();
    });

    it.each([
      ['down', 'ArrowDown', 'a', 'tall', 'start'],
      ['up', 'ArrowUp', 'tall', 'a', 'end'],
    ] as const)(
      'scrolls to reveal the caret edge moving %s',
      (_direction, key, sourceName, targetName, expectedBlock) => {
        const cells = [
          new NotebookCellItem({ elementName: 'a', source: 'user', collapsed: true }),
          new NotebookCellItem({ elementName: 'tall', source: 'user', collapsed: true }),
        ];
        renderManager(buildManager(cells, true));

        const sourceFrame = screen.getByText(sourceName).closest('[tabindex]') as HTMLElement;
        const targetFrame = screen.getByText(targetName).closest('[tabindex]') as HTMLElement;
        jest.spyOn(targetFrame, 'getBoundingClientRect').mockReturnValue({ height: 2000 } as DOMRect);
        const scrollIntoView = jest.spyOn(targetFrame, 'scrollIntoView');

        sourceFrame.focus();
        fireEvent.keyDown(sourceFrame, { key });

        expect(scrollIntoView).toHaveBeenCalledWith(expect.objectContaining({ block: expectedBlock }));
      }
    );
  });

  describe('backspace on an empty cell', () => {
    function emptyCell(elementName: string) {
      return new NotebookCellItem({
        elementName,
        source: 'user',
        content: { kind: 'Markdown', spec: { text: '' } },
      });
    }

    it('removes an empty cell and puts the caret back in the one above', async () => {
      const cells = buildNarrativeCells(['a', 'b']);
      cells.push(emptyCell('blank'), ...buildNarrativeCells(['c']));
      const { manager, user } = renderManager(buildManager(cells, true));

      const editors = await screen.findAllByLabelText('Markdown');
      await user.click(editors[2]);
      await user.keyboard('{Backspace}');

      expect(cellNames(manager)).toEqual(['a', 'b', 'c', 'paragraph-1']);
      await waitFor(() => expect(editors[1]).toHaveFocus());
    });

    it('removes an empty code cell without asking for confirmation', async () => {
      const cells = buildNarrativeCells(['a']);
      cells.push(
        new NotebookCellItem({
          elementName: 'blank',
          source: 'user',
          content: { kind: 'Code', spec: { code: '', language: 'sql' } },
        }),
        ...buildNarrativeCells(['b'])
      );
      const publish = jest.spyOn(appEvents, 'publish');
      const { manager, user } = renderManager(buildManager(cells, true));

      await user.click(await screen.findByLabelText('Code'));
      await user.keyboard('{Backspace}');

      expect(publish).not.toHaveBeenCalled();
      expect(cellNames(manager)).toEqual(['a', 'b', 'paragraph-1']);
      await waitFor(() => expect(screen.getByDisplayValue('Cell a')).toHaveFocus());
    });

    it('hands the caret to the next cell when the first cell is empty', async () => {
      const { manager, user } = renderManager(buildManager([emptyCell('blank'), ...buildNarrativeCells(['a'])], true));

      await user.click((await screen.findAllByLabelText('Markdown'))[0]);
      await user.keyboard('{Backspace}');

      expect(cellNames(manager)).toEqual(['a', 'paragraph-1']);
      await waitFor(() => expect(screen.getByDisplayValue('Cell a')).toHaveFocus());
    });

    it('keeps a cell that still has text', async () => {
      const { manager, user } = renderManager(buildManager(buildNarrativeCells(['a']), true));

      await user.click(await screen.findByDisplayValue('Cell a'));
      await user.keyboard('{Backspace}');

      expect(cellNames(manager)).toEqual(['a', 'paragraph-1']);
      expect(manager.state.cells[0].state.content).toEqual({ kind: 'Markdown', spec: { text: 'Cell ' } });
    });

    it('keeps the only cell so the notebook still has a place to type', async () => {
      const { manager, user } = renderManager(buildManager([], true));

      const editor = await screen.findByLabelText('Markdown');
      await user.click(editor);
      await user.keyboard('{Backspace}');

      expect(cellNames(manager)).toEqual(['paragraph-1']);
      expect(editor).toHaveFocus();
    });

    it('moves focus up from the trailing empty slot without deleting or recording undo history', async () => {
      const manager = buildManager(buildNarrativeCells(['a']), true);
      const history = attachHistory(manager);
      const { user } = renderManager(manager);

      const editors = await screen.findAllByLabelText('Markdown');
      await user.click(editors[1]);
      await user.keyboard('{Backspace}');

      expect(cellNames(manager)).toEqual(['a', 'paragraph-1']);
      expect(history.state.canUndo).toBe(false);
      await waitFor(() => expect(editors[0]).toHaveFocus());
    });
  });
});

// What NotebookLayoutManagerRenderer's onAdvance hands to insertCellAfter on Enter — pulled out here
// since MarkdownCell's own Enter binding lives inside a real CodeMirror keymap, which this file's
// mocked InternalCodeMirrorEditor never actually runs (see the mock's own doc comment above).
describe('splitSeed', () => {
  it('defers to insertCellAfter’s own empty-paragraph default outside a list', () => {
    expect(splitSeed('', undefined)).toEqual({ text: undefined, caretOffset: 0 });
  });

  it('carries a plain paragraph’s leftover text as-is, uncontaminated by any marker', () => {
    expect(splitSeed('rest of the sentence', undefined)).toEqual({ text: 'rest of the sentence', caretOffset: 0 });
  });

  it('seeds a fresh empty item when Enter lands at the end of the list', () => {
    expect(splitSeed('', '- ')).toEqual({ text: '- ', caretOffset: 2 });
  });

  it('prefixes the marker onto text left on the caret’s own line', () => {
    expect(splitSeed('rest of the item', '- ')).toEqual({ text: '- rest of the item', caretOffset: 2 });
  });

  // The bug: Enter at the end of an item that already has further items below it (typed into this
  // same cell via Shift+Enter) used to glue the marker onto the *whole* remainder, prefixing a stray
  // empty item ahead of the next one instead of just handing it over.
  it('hands a later, already-marked item over untouched instead of prefixing it with an empty one', () => {
    expect(splitSeed('\n- item three', '- ')).toEqual({ text: '- item three', caretOffset: 0 });
  });

  it('still prefixes the marker when the caret’s own line has text ahead of later items', () => {
    expect(splitSeed('rest of item two\n- item three', '- ')).toEqual({
      text: '- rest of item two\n- item three',
      caretOffset: 2,
    });
  });
});

// Comments anchor to a cell by its element name, so a name must never be handed to a second cell: a
// counter reissues the one a deleted cell freed, and the deleted cell's comments would follow it.
describe('NotebookLayoutManager element names', () => {
  beforeEach(() => {
    useRealElementNames = true;
  });

  afterEach(() => {
    useRealElementNames = false;
  });

  it('does not reissue the name of a deleted cell', () => {
    const manager = buildManager(buildNarrativeCells(['a']));

    const first = manager.addCell('heading', 1)!;
    const deleted = first.state.elementName;
    manager.removeCell(first);
    const second = manager.addCell('heading', 1)!;

    expect(second.state.elementName).not.toBe(deleted);
    expect(second.state.elementName).toMatch(/^heading-[a-z0-9]{6}$/);
  });

  it('keeps the name of a deleted cell through undo and redo', () => {
    const manager = buildManager(buildNarrativeCells(['a']));
    const history = attachHistory(manager);
    const cell = manager.addCell('heading', 1)!;
    const name = cell.state.elementName;

    manager.removeCell(cell);
    expect(cellNames(manager)).toEqual(['a']);

    history.undo();
    expect(cellNames(manager)).toEqual(['a', name]);
    expect(manager.state.cells[1]).toBe(cell);

    history.redo();
    expect(cellNames(manager)).toEqual(['a']);

    history.undo();
    expect(cellNames(manager)).toEqual(['a', name]);
  });

  it('names a copy from the block type so copies of copies do not grow the name', () => {
    const manager = buildManager(buildNarrativeCells(['a']));

    manager.duplicateCell(manager.state.cells[0]);
    manager.duplicateCell(manager.state.cells[1]);

    expect(cellNames(manager).slice(1)).toEqual([
      expect.stringMatching(/^paragraph-[a-z0-9]{6}$/),
      expect.stringMatching(/^paragraph-[a-z0-9]{6}$/),
    ]);
    expect(new Set(cellNames(manager)).size).toBe(3);
  });

  it('leaves the names of existing cells alone', () => {
    const manager = buildManager(buildNarrativeCells(['heading-2', 'paragraph-1']));

    manager.addCell('code', 2);

    expect(cellNames(manager).slice(0, 2)).toEqual(['heading-2', 'paragraph-1']);
  });
});
