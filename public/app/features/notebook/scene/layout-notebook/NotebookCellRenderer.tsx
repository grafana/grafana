import { css } from '@emotion/css';
import { offset, useDismiss, useFloating, useInteractions } from '@floating-ui/react';
import { type CSSProperties, type ReactNode, Suspense, useCallback, useEffect, useId, useRef, useState } from 'react';
import { useMeasure } from 'react-use';

import { CoreApp, type GrafanaTheme2 } from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { SceneDataTransformer, useSceneObjectState, type VizPanel } from '@grafana/scenes';
import { Box, floatingUtils, IconButton, Portal, Stack, useStyles2 } from '@grafana/ui';
import { getQueryRunnerFor } from 'app/features/dashboard-scene/utils/getQueryRunnerFor';
import { isLibraryPanel } from 'app/features/dashboard-scene/utils/utils';
import { useQueryLibraryContext } from 'app/features/explore/QueryLibrary/QueryLibraryContext';
import { NOTEBOOK_BLOCK_INSERT_VIA } from 'app/features/notebook/analytics/types';
import { type CellContentKind } from 'app/features/notebook/types';

import { cellSummary, useNotebookSidebar } from '../NotebookSidebarContext';

import { type NotebookCellItem } from './NotebookCellItem';
import { NotebookFoldedRow, NotebookFoldToggle } from './NotebookFoldedRow';
import { NotebookPanelActions } from './NotebookPanelActions';
import { PanelQueryEditor } from './PanelQueryEditor';
import { MarkdownCell } from './cells/MarkdownCell';
import { cellTypeRegistry } from './cells/cellTypeRegistry';
import { NotebookBlockTypeMenu, type NotebookBlockType } from './edit/NotebookBlockTypeMenu';
import { NotebookCellTimeRangeControl } from './edit/NotebookCellTimeRangeControl';

// A lone VizPanel fills its parent, so the parent needs a resolved height (not just
// min-height) or PanelChrome measures 0 and nothing shows.
const PANEL_HEIGHT = 300;

/**
 * The focus/editing props every level between NotebookCellFrame and a cell's actual renderer just
 * forwards, unread, to the next level down — kept as one shared shape rather than retyped at each of
 * NotebookCellRenderer, NarrativeCell, and SpecialMarkdownCell. See NotebookCellFrame's own doc
 * comments on `autoFocus`/`focusRequestId`/`onAdvance`/`onFocusRequest` for what each one means.
 */
interface NarrativeCellFocusProps {
  isEditing: boolean;
  autoFocus?: boolean;
  focusRequestId?: number;
  caretOffset?: number;
  scrollAlign?: ScrollLogicalPosition;
  onAdvance?: (remainder: string, marker?: string) => void;
  onFocusRequest?: () => void;
  onNavigate?: (direction: 'up' | 'down') => void;
  onBackspace?: () => void;
}

// A notebook cell is one of two things: a panel (a chart) or narrative content (a markdown or
// code block). This chooses the matching renderer, or shows a compact placeholder when the cell
// is collapsed.
export function NotebookCellRenderer({
  cell,
  isEditing,
  autoFocus,
  focusRequestId,
  caretOffset,
  scrollAlign,
  onAdvance,
  onFocusRequest,
  onNavigate,
  onBackspace,
  onDuplicate,
  onDelete,
}: { cell: NotebookCellItem; onDuplicate?: () => void; onDelete?: () => void } & NarrativeCellFocusProps) {
  const { body: panel, content: narrative, collapsed, elementName } = cell.useState();
  const sidebar = useNotebookSidebar();

  // Panel and Collapsed cells have no caret of their own to detect an ArrowUp/Down boundary with —
  // NotebookCellFrame's own frame wrapper already handles that case, so `onNavigate` isn't threaded
  // any further down for either of them.
  if (collapsed) {
    return <CollapsedCell name={elementName} />;
  }

  // The narrow sidebar folds a cell to one line until it is opened.
  if (sidebar?.foldable && !sidebar.isOpen(cell)) {
    return <NotebookFoldedRow cell={cell} onToggle={() => sidebar.toggle(cell)} />;
  }

  if (panel) {
    const panelCell = (
      <PanelCell
        cell={cell}
        panel={panel}
        isEditing={isEditing}
        autoFocus={autoFocus}
        onDuplicate={onDuplicate}
        onDelete={onDelete}
      />
    );

    return sidebar?.foldable ? (
      <SidebarFoldColumn
        cell={cell}
        onToggle={() => sidebar.toggle(cell)}
        onViewPanel={sidebar.onViewPanel ? () => sidebar.onViewPanel?.(cell) : undefined}
      >
        {panelCell}
      </SidebarFoldColumn>
    ) : (
      panelCell
    );
  }

  if (narrative) {
    const narrativeCell = (
      <NarrativeCell
        cell={cell}
        content={narrative}
        isEditing={isEditing}
        autoFocus={autoFocus}
        focusRequestId={focusRequestId}
        caretOffset={caretOffset}
        scrollAlign={scrollAlign}
        onAdvance={onAdvance}
        onFocusRequest={onFocusRequest}
        onNavigate={onNavigate}
        onBackspace={onBackspace}
      />
    );

    return sidebar?.foldable ? (
      <SidebarFoldColumn cell={cell} onToggle={() => sidebar.toggle(cell)}>
        {narrativeCell}
      </SidebarFoldColumn>
    ) : (
      narrativeCell
    );
  }

  return null;
}

/**
 * An open item in the narrow sidebar: the item, with a small column beside it holding the control
 * that folds it back to one line (and, for a panel, View panel).
 */
function SidebarFoldColumn({
  cell,
  onToggle,
  onViewPanel,
  children,
}: {
  cell: NotebookCellItem;
  onToggle: () => void;
  onViewPanel?: () => void;
  children: ReactNode;
}) {
  const styles = useStyles2(getStyles);
  const label = cellSummary(cell) || t('notebook.sidebar.this-item', 'this item');

  return (
    <div className={styles.foldColumnRow}>
      <div className={styles.foldColumnContent}>{children}</div>
      <div className={styles.foldColumn}>
        <NotebookFoldToggle onToggle={onToggle} label={label} />
        {onViewPanel && (
          <IconButton
            name="expand-arrows"
            size="sm"
            tooltip={t('notebook.sidebar.view-panel', 'View panel')}
            onClick={onViewPanel}
          />
        )}
      </div>
    </div>
  );
}

function PanelCell({
  cell,
  panel,
  isEditing,
  autoFocus,
  onDuplicate,
  onDelete,
}: {
  cell: NotebookCellItem;
  panel: VizPanel;
  isEditing: boolean;
  autoFocus?: boolean;
  onDuplicate?: () => void;
  onDelete?: () => void;
}) {
  const styles = useStyles2(getStyles);
  // NotebookCellItem has no static Component and is never otherwise activated, so a $timeRange
  // assigned to it would never get its own activate() call without this.
  const { elementName, $timeRange } = useSceneObjectState(cell, { shouldActivateOrKeepAlive: true });
  const { pluginId } = panel.useState();
  const panelHeight = pluginId === 'stat' || pluginId === 'gauge' ? 180 : PANEL_HEIGHT;

  const [queryEditorOpen, setQueryEditorOpen] = useState(Boolean(autoFocus));
  const [queryEditorMounted, setQueryEditorMounted] = useState(Boolean(autoFocus));
  const queryEditorId = useId();
  const hasTimeRange = Boolean($timeRange);
  const focusClockOnMount = useRef(false);
  const clockButtonRef = useCallback((button: HTMLElement | null) => {
    if (button && focusClockOnMount.current) {
      requestAnimationFrame(() => {
        if (button.isConnected && focusClockOnMount.current) {
          focusClockOnMount.current = false;
          button.focus();
        }
      });
    }
  }, []);
  useEffect(() => {
    cell.initializeAutoSuggest(Boolean(autoFocus));
  }, [cell, autoFocus]);
  const [timeRangeOpen, setTimeRangeOpen] = useState(false);
  const canEditQuery = isEditing && isEditableQueryPanel(panel);
  const [toolbarRef, { width: toolbarWidth }] = useMeasure<HTMLDivElement>();
  const panelStyle: CSSProperties & { '--notebook-panel-actions-width': string } = {
    height: panelHeight,
    '--notebook-panel-actions-width': `${toolbarWidth}px`,
  };

  return (
    <Stack direction="column" gap={1}>
      {hasTimeRange && (
        <Box display="flex" justifyContent="flex-end">
          <NotebookCellTimeRangeControl
            cell={cell}
            popoverAlign="end"
            isEditing={isEditing}
            onClear={() => {
              focusClockOnMount.current = true;
            }}
          />
        </Box>
      )}
      <div
        className={styles.panel}
        style={panelStyle}
        data-testid={selectors.pages.Notebooks.Item.panelCell(elementName)}
      >
        <NotebookPanelActions
          cell={cell}
          panel={panel}
          isEditing={isEditing}
          toolbarRef={toolbarRef}
          timeRangeOpen={timeRangeOpen}
          onToggleQueryEditor={
            canEditQuery
              ? () => {
                  setQueryEditorMounted(true);
                  setQueryEditorOpen((open) => !open);
                }
              : undefined
          }
          queryEditorOpen={queryEditorOpen}
          queryEditorId={queryEditorId}
          timeRangeControl={
            isEditing &&
            !hasTimeRange && (
              <NotebookCellTimeRangeControl cell={cell} buttonRef={clockButtonRef} onOpenChange={setTimeRangeOpen} />
            )
          }
          onDuplicate={onDuplicate}
          onDelete={onDelete}
        />
        <panel.Component model={panel} />
      </div>
      {canEditQuery && (
        <div id={queryEditorId} hidden={!queryEditorOpen} className={styles.queryEditor}>
          {queryEditorMounted && <PanelQueryEditor cell={cell} panel={panel} autoFocus={true} />}
        </div>
      )}
    </Stack>
  );
}

// Excludes panels with transformations: this lightweight editor only touches raw queries, not what a
// transformation turns them into. Also excludes library panels: vizPanelToSchemaV2 serializes them
// only as a reference to the shared library panel, so any query edit made here would be silently
// discarded on the next save/reload.
export function isEditableQueryPanel(panel: VizPanel): boolean {
  const queryRunner = getQueryRunnerFor(panel);
  if (!queryRunner || isLibraryPanel(panel)) {
    return false;
  }

  return !(panel.state.$data instanceof SceneDataTransformer && panel.state.$data.state.transformations.length > 0);
}

// A narrative cell: markdown or code, rendered by the component registered for its content kind.
//
// Edits go back through the layout manager rather than straight onto this cell, because a cell
// cannot see the siblings that may reference the same element. They end up on cell state, which is
// where transformNotebookSceneToSaveModel reads content from — so an export (and, later, a save)
// serializes what the reader actually sees. Nothing is persisted to the API yet.
//
// onAdvance bypasses the generic cellTypeRegistry path — pushing placeholder text, the "/" block
// menu, or onSubmit into the shared registry contract would mean every other renderer (CodeCell
// included) has to explicitly opt out of behavior that only ever applies to markdown cells.
function NarrativeCell({
  cell,
  content,
  isEditing,
  autoFocus,
  focusRequestId,
  caretOffset,
  scrollAlign,
  onAdvance,
  onFocusRequest,
  onNavigate,
  onBackspace,
}: { cell: NotebookCellItem; content: CellContentKind } & NarrativeCellFocusProps) {
  const styles = useStyles2(getStyles);

  if (content.kind === 'Markdown') {
    return (
      <div className={styles.content}>
        <SpecialMarkdownCell
          cell={cell}
          content={content}
          isEditing={isEditing}
          autoFocus={autoFocus}
          focusRequestId={focusRequestId}
          caretOffset={caretOffset}
          scrollAlign={scrollAlign}
          onAdvance={onAdvance}
          onFocusRequest={onFocusRequest}
          onNavigate={onNavigate}
          onBackspace={onBackspace}
        />
      </div>
    );
  }

  const registered = cellTypeRegistry.getIfExists(content.kind);
  if (!registered) {
    return null;
  }

  const Renderer = registered.render;
  return (
    <div className={styles.content}>
      <Suspense fallback={content.kind === 'Code' ? <pre>{content.spec.code}</pre> : null}>
        <Renderer
          content={content}
          isEditing={isEditing}
          autoFocus={autoFocus}
          focusRequestId={focusRequestId}
          caretOffset={caretOffset}
          scrollAlign={scrollAlign}
          cell={cell}
          onChange={(updated) => cell.onContentChange(updated)}
          onNavigate={onNavigate}
          onBackspace={onBackspace}
        />
      </Suspense>
    </div>
  );
}

/**
 * The markdown-only behaviors no other cell needs:
 * - Placeholder text and the "/" block-type menu (the same one NotebookCellAddButton uses) — keyed
 *   off whether *this cell's own content* is currently empty, not its position in the document. Any
 *   empty markdown cell gets these, and loses them again the moment it has real content — including a
 *   cell the reader typed into, then deleted everything from. The placeholder itself needs no extra
 *   gating here at all: CM6's own placeholder extension already only renders while the document is
 *   empty (see MarkdownCell's `placeholder` prop), so passing the text unconditionally is enough.
 * - `onAdvance` hands the caret to a fresh cell inserted right after this one on Enter — see
 *   MarkdownCell's own onSubmit doc comment.
 * - `focusRequestId` re-asserts the caret on *this* cell even when it was already the target — see
 *   useFocusExtension's own doc comment. Needed because picking Paragraph/Heading from the "/" menu
 *   below converts this cell in place rather than swapping it for a different one.
 */
function SpecialMarkdownCell({
  cell,
  content,
  isEditing,
  autoFocus,
  focusRequestId,
  caretOffset,
  scrollAlign,
  onAdvance,
  onFocusRequest,
  onNavigate,
  onBackspace,
}: {
  cell: NotebookCellItem;
  content: Extract<CellContentKind, { kind: 'Markdown' }>;
} & NarrativeCellFocusProps) {
  const [menuOpen, setMenuOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const { openDrawer } = useQueryLibraryContext();

  const {
    refs: { setFloating, setReference },
    floatingStyles,
    context,
  } = useFloating({
    open: menuOpen,
    onOpenChange: setMenuOpen,
    placement: 'bottom-start',
    strategy: 'fixed',
    middleware: [offset(4), ...floatingUtils.getPositioningMiddleware('bottom-start')],
  });

  // Dismiss the menu on an outside click or Escape — the default useDismiss behavior already skips
  // presses inside `containerRef` (wired below as the reference element) and inside the floating menu
  // itself, matching the reference/floating exclusion this used to hand-roll with document listeners.
  const dismiss = useDismiss(context);
  const { getFloatingProps } = useInteractions([dismiss]);

  useEffect(() => {
    if (containerRef.current) {
      setReference(containerRef.current);
    }
  }, [setReference]);

  const handleChange = (updated: CellContentKind) => {
    if (updated.kind !== 'Markdown') {
      return;
    }
    // Persisted like any other keystroke, deliberately including the "/" itself — picking a type
    // below hands `contentForBlockType`'s starter text to the *same* cell (see NotebookLayoutManager's
    // convertCell), and the underlying CodeMirror editor only clears the "/" still sitting in its live
    // document because that starter text genuinely differs from what's already committed here. Skipping
    // this write when the text was exactly "/" left the "/" uncommitted but *also* unreconciled: the
    // editor's own document still showed it, with nothing left to force it back out.
    cell.onContentChange(updated);

    // A lone "/" is a command as much as it is a character: the menu opens alongside it. Any empty
    // markdown cell offers this, not just a specific position — typing "/" as the very first character
    // is what matters, wherever it happens.
    if (updated.spec.text === '/') {
      setMenuOpen(true);
      return;
    }
    // Any other edit — typing past the "/", backspacing it away, pasting over it — means the reader
    // is no longer asking for the menu, even if they never explicitly dismissed it (clicking away or
    // Escape). Without this, backspacing the "/" back to empty left the menu open and disconnected
    // from what the editor actually shows.
    if (menuOpen) {
      setMenuOpen(false);
    }
  };

  const handlePick = (type: NotebookBlockType) => {
    cell.onConvert(type, NOTEBOOK_BLOCK_INSERT_VIA.SLASH_MENU);
    setMenuOpen(false);
    // Picking a type is a mouse click, which moves DOM focus to the button that was clicked, and a
    // pick that changes content.kind (e.g. "Code") unmounts this cell's editor for a different one
    // entirely — neither a mousedown guard nor MarkdownCell's own autoFocus-transition handling alone
    // would bring the caret back on their own. See NotebookCellFrame's own onFocusRequest doc comment.
    onFocusRequest?.();
  };

  // Unlike handlePick, nothing converts until a query is picked, so cancelling leaves the cell as is.
  const handlePickSavedQuery = () => {
    setMenuOpen(false);
    openDrawer({
      onSelectQuery: async (query, title) => {
        await cell
          .getParentLayout()
          .convertCellFromSavedQuery(cell, query, title, NOTEBOOK_BLOCK_INSERT_VIA.SLASH_MENU);
        onFocusRequest?.();
      },
      options: { context: CoreApp.Notebook },
    });
  };

  return (
    <div ref={containerRef}>
      <MarkdownCell
        content={content}
        isEditing={isEditing}
        autoFocus={autoFocus}
        focusRequestId={focusRequestId}
        caretOffset={caretOffset}
        scrollAlign={scrollAlign}
        placeholder={t('notebook.add-block.prompt', 'Type to start writing — press / for blocks')}
        onChange={handleChange}
        onSubmit={onAdvance}
        onBackspace={onBackspace}
        // The "/" menu is a click-only typeahead popover with no arrow-key handling of its own, and
        // "/" is always this cell's only line — without this guard, ArrowUp/Down would immediately
        // read as "at the boundary" and jump to a different cell out from under the open menu.
        onNavigate={menuOpen ? undefined : onNavigate}
      />
      {menuOpen && (
        <Portal>
          <div ref={setFloating} style={floatingStyles} {...getFloatingProps()}>
            <NotebookBlockTypeMenu onPick={handlePick} onPickSavedQuery={handlePickSavedQuery} />
          </div>
        </Portal>
      )}
    </div>
  );
}

// A collapsed cell: shows only the element name, whatever the cell's type.
function CollapsedCell({ name }: { name: string }) {
  const styles = useStyles2(getStyles);

  return <div className={styles.collapsed}>{name}</div>;
}

const getStyles = (theme: GrafanaTheme2) => ({
  queryEditor: css({
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
    padding: theme.spacing(1),
    background: theme.colors.background.secondary,
  }),
  panel: css({
    position: 'relative',
    '.show-on-hover:has(> :only-child:empty)': {
      display: 'none',
    },
    [`[data-testid="${selectors.components.Panels.Panel.headerContainer}"]`]: {
      paddingRight: `calc(var(--notebook-panel-actions-width, 0px) + ${theme.spacing(2)})`,
    },
    // Inert on screen: only a print/PDF layout reads it, where a split panel is a chart cut in half.
    breakInside: 'avoid',
    pageBreakInside: 'avoid',
    '&:hover, &:focus-within': {
      '[data-notebook-panel-actions], [data-notebook-title-action]': {
        opacity: 1,
        pointerEvents: 'auto',
      },
    },
  }),
  content: css({
    padding: theme.spacing(1, 0),
  }),
  foldColumnRow: css({
    display: 'flex',
    alignItems: 'flex-start',
    gap: theme.spacing(0.5),
  }),
  foldColumnContent: css({
    flex: 1,
    minWidth: 0,
  }),
  foldColumn: css({
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    paddingTop: theme.spacing(1),
  }),
  collapsed: css({
    padding: theme.spacing(1),
    color: theme.colors.text.secondary,
    fontStyle: 'italic',
  }),
});
