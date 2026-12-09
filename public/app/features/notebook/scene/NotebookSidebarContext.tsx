import { createContext, type ReactNode, useContext } from 'react';

import { type NotebookCellItem } from './layout-notebook/NotebookCellItem';

/**
 * How a notebook reads when it is docked in the Notebooks sidebar rather than shown as a page.
 *
 * Like NotebookEmbeddedContext, this belongs to the tree the notebook is drawn in, not to the
 * document: the same scene can be on the /notebooks route and in the sidebar at once. Nothing here is
 * saved; fold state is a way of reading the notebook, not part of it.
 *
 * Without a provider every hook below returns undefined, so the page is unaffected.
 */
export interface NotebookSidebarPresentation {
  /**
   * The sidebar is narrow (under 520px): panels and code fold into one-line rows, notes and headings
   * can fold, and a folded heading folds its section. From 520px it reads like the page and nothing
   * folds.
   */
  foldable: boolean;
  /** Whether a cell shows open. Always true while not foldable. */
  isOpen: (cell: NotebookCellItem) => boolean;
  toggle: (cell: NotebookCellItem) => void;
  /** The cell that just landed from Add to notebook, briefly highlighted. */
  highlightedKey?: string;
  /** Opens a panel full size over the page, like a dashboard's View. */
  onViewPanel?: (cell: NotebookCellItem) => void;
  /** Shown beside the title: the sidebar's notebook switcher. */
  titleAccessory?: ReactNode;
  /** The sidebar shows share, the edit mode menu and More actions in its own header instead. */
  hideToolbar?: boolean;
  /**
   * The sidebar's own compact time row (undo/redo, then the time range), shown under the title. While
   * set, the controls row above the document is not drawn.
   */
  belowTitle?: ReactNode;
}

const NotebookSidebarContext = createContext<NotebookSidebarPresentation | undefined>(undefined);

export function NotebookSidebarProvider({
  value,
  children,
}: {
  value: NotebookSidebarPresentation;
  children: ReactNode;
}) {
  return <NotebookSidebarContext.Provider value={value}>{children}</NotebookSidebarContext.Provider>;
}

export function useNotebookSidebar(): NotebookSidebarPresentation | undefined {
  return useContext(NotebookSidebarContext);
}

const HEADING_PATTERN = /^\s{0,3}#{1,6}\s/;

/** Panels and code: what a capture is, and what folds to a row by default. */
export function isCaptureCell(cell: NotebookCellItem): boolean {
  const { body, content } = cell.state;
  return Boolean(body) || content?.kind === 'Code';
}

export function isHeadingCell(cell: NotebookCellItem): boolean {
  const { content } = cell.state;
  return content?.kind === 'Markdown' && HEADING_PATTERN.test(content.spec.text);
}

/** The cell's text as one line, for its folded row. */
export function cellSummary(cell: NotebookCellItem): string {
  const { body, content } = cell.state;
  if (body) {
    return body.state.title;
  }
  if (content?.kind === 'Code') {
    return firstLine(content.spec.code);
  }
  if (content?.kind === 'Markdown') {
    return firstLine(content.spec.text.replace(HEADING_PATTERN, ''));
  }
  return '';
}

function firstLine(text: string): string {
  return (
    text
      .split('\n')
      .find((line) => line.trim())
      ?.trim() ?? ''
  );
}

/**
 * The cells a folded heading hides: everything after it, down to the next heading. The trailing empty
 * block stays, since it is where you type next.
 */
export function cellsHiddenBySection(
  cells: NotebookCellItem[],
  isOpen: (cell: NotebookCellItem) => boolean
): Set<string> {
  const hidden = new Set<string>();
  let folding = false;
  cells.forEach((cell, index) => {
    if (isHeadingCell(cell)) {
      folding = !isOpen(cell);
      return;
    }
    const isTrailingSlot = index === cells.length - 1 && isEmptyMarkdownCell(cell);
    if (folding && !isTrailingSlot && cell.state.key) {
      hidden.add(cell.state.key);
    }
  });
  return hidden;
}

export function isEmptyMarkdownCell(cell: NotebookCellItem): boolean {
  const { content, body } = cell.state;
  return !body && content?.kind === 'Markdown' && !content.spec.text.trim();
}
