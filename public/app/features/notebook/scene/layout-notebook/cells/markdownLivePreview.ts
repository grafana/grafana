import { markdown, markdownLanguage } from '@codemirror/lang-markdown';
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import {
  EditorSelection,
  type ChangeSpec,
  type EditorState,
  type Extension,
  type Range,
  type SelectionRange,
} from '@codemirror/state';
import {
  Decoration,
  type DecorationSet,
  EditorView,
  keymap,
  type KeyBinding,
  ViewPlugin,
  WidgetType,
  type ViewUpdate,
} from '@codemirror/view';
import { type SyntaxNode, type SyntaxNodeRef, type Tree } from '@lezer/common';
import { Strikethrough, TaskList } from '@lezer/markdown';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { toggleSurround } from 'app/plugins/panel/text/v2/editor/editorCommands';

import { headingBoldWeight, headingStyles } from './markdownHeadingStyles';

// Inline marks the toolbar (and, later, other callers) can ask "is the selection already X" about.
// Kept here, next to the decoration logic that walks the same tree, so there is one implementation of
// "what formatting applies at this position," not two.
export const BOLD_NODE = 'StrongEmphasis';
export const ITALIC_NODE = 'Emphasis';
export const INLINE_CODE_NODE = 'InlineCode';
export const LINK_NODE = 'Link';
export const STRIKETHROUGH_NODE = 'Strikethrough';

export const markdownLanguageSupport = markdown({ base: markdownLanguage, extensions: [Strikethrough, TaskList] });

/**
 * Walks from `pos` up through its ancestor nodes, returning the first one whose type is in
 * `typeNames` — e.g. "is the cursor inside bold text, and if so, which node is that." Exported for
 * reuse by the selection format toolbar, which needs the same answer to show a button as active.
 *
 * Tries both of Lezer's `resolve` sides, not just one: `side: 1` finds the node *starting* at `pos`,
 * `side: -1` finds the node *ending* at `pos` — at a node's own trailing edge (most commonly, the
 * cursor at the very end of a cell's last line, e.g. right after typing a fresh list item) there is
 * nothing to its right to descend into, so `side: 1` alone resolves to an ancestor instead and misses
 * the node entirely, even though the cursor is unambiguously "in" it from every other perspective
 * (the decorations covering that same line, drawn by iterating the whole tree rather than resolving a
 * position, don't have this blind spot — that's what made this so easy to miss).
 */
export function findEnclosingMarkNode(tree: Tree, pos: number, typeNames: readonly string[]): SyntaxNode | undefined {
  for (const side of [-1, 1] as const) {
    let node: SyntaxNode | null = tree.resolve(pos, side);
    while (node) {
      if (typeNames.includes(node.name)) {
        return node;
      }
      node = node.parent;
    }
  }
  return undefined;
}

// Containers (quotes, list items) can nest and hold a heading, but nothing nests inside a heading.
const BLOCK_PREFIX = /^(?:[ \t]*(?:>[ \t]?|(?:[-+*]|\d+[.)])[ \t]+(?:\[[ xX]\][ \t]+)?))*(?:[ \t]{0,3}#{1,6}[ \t]+)?/;

/**
 * The part of the main selection an inline mark should wrap. Live preview hides a line's block prefix
 * (`## `, `> `, `- [ ] `) and snaps the cursor past it, so a whole-line selection still starts at the
 * line start and would otherwise wrap the hidden prefix, breaking the block. Starts after that prefix
 * and drops a trailing line break (a triple-click selects it too). Trailing spaces are kept: inline
 * code may end in one, and trimming it would stop an existing span from being recognised and
 * unwrapped. Undefined when there is nothing to wrap or the selection is in code, where the text is
 * literal.
 */
export function inlineMarkRange(state: EditorState): { from: number; to: number } | undefined {
  const { from, to } = state.selection.main;
  if (from === to || findEnclosingMarkNode(syntaxTree(state), from, ['FencedCode', 'CodeBlock'])) {
    return undefined;
  }
  const line = state.doc.lineAt(from);
  const prefix = BLOCK_PREFIX.exec(line.text);
  const start = Math.max(from, line.from + (prefix?.[0].length ?? 0));
  const end = from + state.sliceDoc(from, to).replace(/[\r\n]+$/, '').length;
  return start < end ? { from: start, to: end } : undefined;
}

export function toggleSurroundInline(view: EditorView, before: string, after = before): void {
  const range = inlineMarkRange(view.state);
  const { anchor, head } = view.state.selection.main;
  if (range && (range.from !== Math.min(anchor, head) || range.to !== Math.max(anchor, head))) {
    view.dispatch({
      selection:
        anchor > head ? EditorSelection.range(range.to, range.from) : EditorSelection.range(range.from, range.to),
    });
  }
  toggleSurround(view, before, after);
}

export type InlineMarkKind = 'bold' | 'italic' | 'strikethrough' | 'code';

const INLINE_MARKS: Record<InlineMarkKind, { node: string; marker: string }> = {
  bold: { node: BOLD_NODE, marker: '**' },
  italic: { node: ITALIC_NODE, marker: '*' },
  strikethrough: { node: STRIKETHROUGH_NODE, marker: '~~' },
  code: { node: INLINE_CODE_NODE, marker: '`' },
};

/** Opening and closing delimiter children of an inline mark node, if it has both. */
function delimiterRanges(node: SyntaxNode): Array<{ from: number; to: number }> {
  const marks = node.getChildren(INLINE_MARK_CLOSING_TYPES[node.name]);
  if (marks.length < 2) {
    return [];
  }
  return [marks[0], marks[marks.length - 1]];
}

/**
 * Toggles an inline mark (bold, italic, strikethrough, code) over the selection. Unlike plain
 * `toggleSurround`, the selection is first widened to cover any inline mark whose delimiters it touches,
 * so selecting just a leading or trailing `**` unwraps the span instead of piling more asterisks on.
 * A selection holding several spans of the target mark merges them into one.
 */
export function toggleInlineMark(view: EditorView, kind: InlineMarkKind) {
  const { state } = view;
  const { node: targetName, marker } = INLINE_MARKS[kind];
  const main = state.selection.main;
  // Outside the block prefix; undefined for an empty selection or literal code, where plain wrapping applies.
  const range = inlineMarkRange(state);
  if (!range) {
    toggleSurround(view, marker);
    return;
  }

  const tree = ensureSyntaxTree(state, state.doc.length, 50) ?? syntaxTree(state);
  const inlineNames = Object.keys(INLINE_MARK_CLOSING_TYPES);
  let { from, to } = range;

  // Widening can pull in further nodes (e.g. `***x***`), so repeat until nothing changes.
  for (let changed = true; changed;) {
    changed = false;
    tree.iterate({
      from,
      to,
      enter: (ref) => {
        if (!inlineNames.includes(ref.name) || (ref.from >= from && ref.to <= to)) {
          return;
        }
        const overlapsDelimiter = delimiterRanges(ref.node).some((d) => d.from < to && from < d.to);
        if (overlapsDelimiter) {
          from = Math.min(from, ref.from);
          to = Math.max(to, ref.to);
          changed = true;
        }
      },
    });
  }

  let enclosing: SyntaxNode | undefined;
  const contained: SyntaxNode[] = [];
  const delimiters: Array<{ from: number; to: number }> = [];
  tree.iterate({
    from,
    to,
    enter: (ref) => {
      if (inlineNames.includes(ref.name)) {
        delimiters.push(...delimiterRanges(ref.node));
      }
      if (ref.name !== targetName) {
        return;
      }
      if (ref.from <= from && to <= ref.to) {
        enclosing = ref.node;
      } else if (ref.from >= from && ref.to <= to) {
        contained.push(ref.node);
      }
    },
  });

  const changes: ChangeSpec[] = [];
  const unwrap = (node: SyntaxNode) => {
    for (const d of delimiterRanges(node)) {
      changes.push({ from: d.from, to: d.to });
    }
  };

  // Only actual delimiters count: a literal `_` next to the span is content, so the selection gets wrapped.
  const onlyDelimiters = (start: number, end: number) => {
    for (let pos = start; pos < end;) {
      const d = delimiters.find((r) => r.from <= pos && pos < r.to);
      if (!d) {
        return false;
      }
      pos = d.to;
    }
    return true;
  };
  const [only] = contained;
  const onlyMarkedSpan =
    !enclosing && contained.length === 1 && onlyDelimiters(from, only.from) && onlyDelimiters(only.to, to);

  if (enclosing) {
    unwrap(enclosing);
  } else if (onlyMarkedSpan) {
    unwrap(only);
  } else {
    contained.forEach(unwrap);
    changes.push({ from, insert: marker }, { from: to, insert: marker });
  }

  const changeSet = state.changes(changes);
  view.dispatch({
    changes: changeSet,
    selection:
      main.anchor > main.head
        ? EditorSelection.range(changeSet.mapPos(to, -1), changeSet.mapPos(from, 1))
        : EditorSelection.range(changeSet.mapPos(from, 1), changeSet.mapPos(to, -1)),
    userEvent: 'input',
  });
  view.focus();
}

/**
 * Which kind of list `pos` sits inside, if any — drives the Bulleted/Numbered list toolbar buttons'
 * active state, the same way `findEnclosingMarkNode` drives Bold/Italic/etc. (a plain node-type check
 * doesn't fit here: both list kinds share the `ListItem` node, so the answer depends on its parent).
 */
export function enclosingListKind(tree: Tree, pos: number): 'bullet' | 'ordered' | 'checklist' | undefined {
  const listItem = findEnclosingMarkNode(tree, pos, ['ListItem']);
  if (listItem?.getChild('Task')) {
    return 'checklist';
  }
  if (listItem?.parent?.name === 'BulletList') {
    return 'bullet';
  }
  if (listItem?.parent?.name === 'OrderedList') {
    return 'ordered';
  }
  return undefined;
}

/**
 * The marker a new list item continuing from `pos` should start with — `'- '` for a bullet, the next
 * number followed by `'. '` for an ordered item — or `undefined` when `pos` isn't on a list line at
 * all, or is on one with nothing but its own marker. That empty-item case is deliberate: pressing Enter
 * on a bare, otherwise-empty bullet is the conventional "I'm done with this list" gesture in most text
 * editors, not "add another empty bullet."
 */
export function nextListContinuation(state: EditorState, pos: number): string | undefined {
  const listItem = findEnclosingMarkNode(syntaxTree(state), pos, ['ListItem']);
  const marker = listItem?.getChild('ListMark');
  if (!listItem || !marker) {
    return undefined;
  }

  const taskMarker = listItem.getChild('Task')?.getChild('TaskMarker');
  const hasContent = state.sliceDoc(taskMarker?.to ?? marker.to, listItem.to).trim().length > 0;
  if (!hasContent) {
    return undefined;
  }

  if (taskMarker) {
    return '- [ ] ';
  }
  if (listItem.parent?.name === 'BulletList') {
    return '- ';
  }
  if (listItem.parent?.name === 'OrderedList') {
    const currentNumber = parseInt(state.sliceDoc(marker.from, marker.to), 10);
    return Number.isNaN(currentNumber) ? undefined : `${currentNumber + 1}. `;
  }
  return undefined;
}

interface OrderedTaskItem {
  listItem: SyntaxNode;
  marker: SyntaxNode;
  taskMarker: SyntaxNode;
  hasContent: boolean;
}

/**
 * The ordered task item at `pos` — its list item node, list marker, task marker, and whether it
 * holds anything beyond its own markers — or `undefined` when `pos` is not on an ordered task.
 * Shared by the continuation and list-exit decisions so the two cannot drift apart: Enter must
 * continue exactly the items this does not report as empty, and exit exactly the ones it does.
 */
function orderedTaskItemAt(state: EditorState, pos: number): OrderedTaskItem | undefined {
  const listItem = findEnclosingMarkNode(syntaxTree(state), pos, ['ListItem']);
  const marker = listItem?.getChild('ListMark');
  if (!listItem || !marker || listItem.parent?.name !== 'OrderedList') {
    return undefined;
  }
  const taskMarker = listItem.getChild('Task')?.getChild('TaskMarker');
  if (!taskMarker) {
    return undefined;
  }
  const hasContent = state.sliceDoc(taskMarker.to, listItem.to).trim().length > 0;
  return { listItem, marker, taskMarker, hasContent };
}

/**
 * The continuation for an ordered task item at `pos` — its indentation, the next number, and an
 * unchecked box (e.g. `  2. [ ] `) — or `undefined` when `pos` isn't on an ordered task, or the item
 * has nothing but its own markers. This needs its own helper because the editor delegates checklist
 * continuation to CodeMirror's markup command, and that command continues the number but drops the
 * box: `1. [x] First` followed by Enter becomes `2. ` instead of `2. [ ] `.
 */
export function nextOrderedTaskContinuation(state: EditorState, pos: number): string | undefined {
  const item = orderedTaskItemAt(state, pos);
  if (!item || !item.hasContent) {
    return undefined;
  }
  // Continuing from inside the hidden prefix (the caret before the end of the checkbox, reached
  // with Home or arrow keys) would split the marker; only continue once the caret is past it.
  if (pos < item.taskMarker.to) {
    return undefined;
  }
  const markerText = state.sliceDoc(item.marker.from, item.marker.to);
  const currentNumber = parseInt(markerText, 10);
  if (Number.isNaN(currentNumber)) {
    return undefined;
  }
  // The continuation repeats everything before the marker on its line (indentation and any
  // blockquote marks), so a quoted or nested task continues inside its own context, and it
  // keeps the marker's own delimiter: CommonMark treats `1)` continued as `2.` as a new list.
  const line = state.doc.lineAt(item.listItem.from);
  const prefix = line.text.slice(0, item.listItem.from - line.from);
  const delimiter = markerText.trimEnd().slice(-1);
  return `${prefix}${currentNumber + 1}${delimiter} [ ] `;
}

/**
 * The marker range of an ordered task item at `pos` that holds nothing but its own markers
 * (the caret line is just `2. [ ] `), or `undefined` when `pos` isn't on such an item. Enter
 * there should leave the list, the way it does for bullet tasks and plain ordered items, but
 * CodeMirror's markup continuation counts the checkbox as content on an ordered item and
 * continues the number instead, so the editor clears the markers itself.
 */
export function emptyOrderedTaskMarkerRange(state: EditorState, pos: number): { from: number; to: number } | undefined {
  const item = orderedTaskItemAt(state, pos);
  if (!item) {
    return unparsedEmptyOrderedTaskRange(state, pos);
  }
  if (item.hasContent) {
    return undefined;
  }
  // Start at the line start, not the item start: the item span excludes its leading indent,
  // so clearing from there would leave a nested item's indentation behind on the emptied line.
  // A blockquote prefix is not indentation, though: keep the quote marks, the spacing
  // between them, and one space after the last mark, so the emptied line stays inside its
  // quotes without keeping the list indentation that followed the prefix.
  const line = state.doc.lineAt(item.listItem.from);
  const quotePrefix = line.text.match(/^\s*(?:>\s*)*> ?/)?.[0] ?? '';
  return { from: line.from + quotePrefix.length, to: item.listItem.to };
}

/**
 * The list-exit range for an empty ordered task the parser folded into the parent item's
 * paragraph: a nested `2. [ ] ` with nothing after the box gets no list item node of its own
 * (the parser only opens the nested list once the item has content), so the tree lookup in
 * emptyOrderedTaskMarkerRange misses it. Inside a list item, the line alone — an ordered
 * marker and a box, and nothing else — is enough to recognize it.
 */
function unparsedEmptyOrderedTaskRange(state: EditorState, pos: number): { from: number; to: number } | undefined {
  const line = state.doc.lineAt(pos);
  if (!/^\s*(?:>\s*)*\d+[.)]\s+\[[ xX]\]\s*$/.test(line.text)) {
    return undefined;
  }
  // The line can be literal code inside the item instead — a fenced or indented block whose
  // text happens to look like an empty task. Code is not a list item, so it never exits.
  if (findEnclosingMarkNode(syntaxTree(state), pos, ['FencedCode', 'CodeBlock'])) {
    return undefined;
  }
  if (!findEnclosingMarkNode(syntaxTree(state), pos, ['ListItem'])) {
    return undefined;
  }
  const quotePrefix = line.text.match(/^\s*(?:>\s*)*> ?/)?.[0] ?? '';
  return { from: line.from + quotePrefix.length, to: line.to };
}

/**
 * Change specs renumbering every item after the ordered task at `pos` in its list, in
 * sequence, for when a continuation is inserted ahead of them: the inserted item takes the
 * next number, and the items behind it follow in sequence whether they are tasks or not,
 * so repeated or gapped source numbers cannot leave duplicates behind. Each item keeps
 * its own delimiter. Empty when the item at `pos` is the last of its list or is not an
 * ordered task.
 */
export function followingOrderedTaskRenumber(state: EditorState, pos: number): ChangeSpec[] {
  const item = orderedTaskItemAt(state, pos);
  if (!item) {
    return [];
  }
  const currentNumber = parseInt(state.sliceDoc(item.marker.from, item.marker.to), 10);
  if (Number.isNaN(currentNumber)) {
    return [];
  }
  let nextNumber = currentNumber + 2;
  const changes: ChangeSpec[] = [];
  for (let sibling = item.listItem.nextSibling; sibling && sibling.name === 'ListItem'; sibling = sibling.nextSibling) {
    const siblingMarker = sibling.getChild('ListMark');
    if (!siblingMarker) {
      break;
    }
    const markerText = state.sliceDoc(siblingMarker.from, siblingMarker.to);
    const number = parseInt(markerText, 10);
    if (Number.isNaN(number)) {
      break;
    }
    const delimiter = markerText.trimEnd().slice(-1);
    if (number !== nextNumber) {
      changes.push({ from: siblingMarker.from, to: siblingMarker.to, insert: `${nextNumber}${delimiter}` });
    }
    nextNumber++;
  }
  return changes;
}

/** Converts selected lines to checklist items, or removes the markers when all are already tasks. */
export function toggleChecklist(view: EditorView): void {
  toggleList(view, 'checklist');
}

export function toggleBulletedList(view: EditorView): void {
  toggleList(view, 'bullet');
}

function toggleList(view: EditorView, kind: 'bullet' | 'checklist'): void {
  const { state } = view;
  const { from, to } = state.selection.main;
  const first = state.doc.lineAt(from).number;
  const last = state.doc.lineAt(to > from && state.doc.lineAt(to).from === to ? to - 1 : to).number;
  const lines = Array.from({ length: last - first + 1 }, (_, index) => state.doc.line(first + index));
  const prefix = /^([ \t]*)(?:#{1,6}[ \t]+|(?:[-+*]|\d+[.)])[ \t]+(?:\[[ xX]\][ \t]+)?)/;
  const task = /^\s*(?:[-+*]|\d+[.)])\s+\[[ xX]\]\s+/;
  const bullet = /^[ \t]*[-+*][ \t]+/;
  const remove = lines.every((line) =>
    kind === 'checklist' ? task.test(line.text) : bullet.test(line.text) && !task.test(line.text)
  );
  const changes = state.changes(
    lines.map((line) => {
      const match = prefix.exec(line.text);
      const indentation = match?.[1] ?? /^\s*/.exec(line.text)![0];
      return {
        from: line.from + indentation.length,
        to: line.from + (match?.[0].length ?? indentation.length),
        insert: remove
          ? ''
          : kind === 'bullet'
            ? '- '
            : task.test(line.text)
              ? match![0].slice(indentation.length)
              : '- [ ] ',
      };
    })
  );
  view.dispatch({ changes, selection: state.selection.map(changes, 1), userEvent: 'input' });
  view.focus();
}

class TaskCheckboxWidget extends WidgetType {
  constructor(
    private checked: boolean,
    private label: string
  ) {
    super();
  }

  eq(other: TaskCheckboxWidget): boolean {
    return this.checked === other.checked && this.label === other.label;
  }

  toDOM(view: EditorView): HTMLElement {
    const wrapper = document.createElement('span');
    wrapper.contentEditable = 'false';
    wrapper.className = 'cm-md-task-checkbox';
    const checkbox = document.createElement('input');
    checkbox.type = 'checkbox';
    wrapper.appendChild(checkbox);
    this.updateDOM(wrapper, view);
    checkbox.addEventListener('click', (event) => {
      if (view.state.readOnly) {
        return;
      }
      // Widgets can be reused after edits earlier in the document, so resolve their current position.
      const from = view.posAtDOM(wrapper);
      if (!/^\[[ xX]\]$/.test(view.state.sliceDoc(from, from + 3))) {
        return;
      }
      view.dispatch({
        changes: { from: from + 1, to: from + 2, insert: checkbox.checked ? 'x' : ' ' },
        selection: event.detail > 0 ? { anchor: view.state.doc.lineAt(from).to } : undefined,
        userEvent: 'input',
      });
      // Pointer ticking should not leave subsequent typing trapped on the checkbox.
      // Keyboard activation keeps focus so Space can still toggle the native control.
      if (event.detail > 0) {
        view.focus();
      }
    });
    return wrapper;
  }

  updateDOM(dom: HTMLElement, view: EditorView): boolean {
    const checkbox = dom.querySelector('input')!;
    checkbox.checked = this.checked;
    checkbox.disabled = view.state.readOnly;
    checkbox.setAttribute('aria-label', this.label || t('notebook.cell.markdown.checklist-item', 'Checklist item'));
    return true;
  }

  ignoreEvent(): boolean {
    return true;
  }
}

// The closing-marker child name for each inline mark node Shift+Enter needs to step around — see
// newlineInsertionPoint. Bold and italic share EmphasisMark (StrongEmphasis vs. Emphasis is what
// distinguishes them, not the marker's own name).
const INLINE_MARK_CLOSING_TYPES: Record<string, string> = {
  [BOLD_NODE]: 'EmphasisMark',
  [ITALIC_NODE]: 'EmphasisMark',
  [INLINE_CODE_NODE]: 'CodeMark',
  [STRIKETHROUGH_NODE]: 'StrikethroughMark',
};

/**
 * Where a newline should actually land when the cursor sits at `pos` — `pos` unchanged, unless `pos`
 * is exactly at the start of an inline mark's own *closing* marker (bold, italic, inline code, or
 * strikethrough — e.g. right after the last bold letter, right before the closing `**`), in which case
 * the newline moves to just after that marker instead.
 *
 * Splitting the line exactly at `pos` would otherwise land the marker on a line of its own, preceded
 * by whitespace (the inserted newline) — CommonMark's flanking rules require a closing emphasis
 * delimiter to *not* be preceded by whitespace, so the split silently breaks the very formatting the
 * reader was typing inside: `**Hello**` followed by Shift+Enter right there reparses as literal,
 * unformatted `**Hello` on one line and a dangling `**` on the next, not two lines of bold text. This
 * applies whether or not the marker happens to be revealed at that instant (see `overlapsSelection`) —
 * the rule comes from CommonMark's own parsing, not from whether the marker is currently visible.
 */
export function newlineInsertionPoint(tree: Tree, pos: number): number {
  const node = findEnclosingMarkNode(tree, pos, Object.keys(INLINE_MARK_CLOSING_TYPES));
  if (!node) {
    return pos;
  }

  const closingType = INLINE_MARK_CLOSING_TYPES[node.name];
  const markers = node.getChildren(closingType);
  const closing = markers[markers.length - 1];
  return closing && pos === closing.from ? closing.to : pos;
}

/**
 * Whether the current selection overlaps `[from, to)` — the rule for "reveal this node's raw markers
 * instead of hiding them." A collapsed caret counts as overlapping only when it sits strictly inside
 * the range, not merely adjacent to it: a caret right after `**bold**` with no gap should not re-reveal
 * markers the reader has already typed past. Exported for direct unit testing of the boundary cases.
 */
export function overlapsSelection(selection: SelectionRange, from: number, to: number): boolean {
  return selection.from < to && from < selection.to;
}

/** Pushes a hidden-marker decoration into both the render set and the atomic-ranges set. See `hide`. */
type Hide = (from: number, to: number) => void;

function wrappedMarkDecorations(
  node: SyntaxNodeRef,
  markType: string,
  className: string,
  reveal: boolean,
  ranges: Array<Range<Decoration>>,
  hide: Hide
) {
  // Styled over the node's whole range regardless of `reveal` — markers included when revealed, so
  // the word still reads as bold/italic/etc. even while its raw `**`/`*` is showing.
  ranges.push(Decoration.mark({ class: className }).range(node.from, node.to));

  if (reveal) {
    return;
  }

  for (let child = node.node.firstChild; child; child = child.nextSibling) {
    if (child.name === markType) {
      hide(child.from, child.to);
    }
  }
}

function headingLevelClass(styles: MarkdownEditorStyles, level: number): string | undefined {
  switch (level) {
    case 1:
      return styles.heading1;
    case 2:
      return styles.heading2;
    case 3:
      return styles.heading3;
    case 4:
      return styles.heading4;
    case 5:
      return styles.heading5;
    case 6:
      return styles.heading6;
    default:
      return undefined;
  }
}

function headingDecorations(
  node: SyntaxNodeRef,
  level: number,
  state: EditorState,
  styles: MarkdownEditorStyles,
  ranges: Array<Range<Decoration>>,
  hide: Hide
) {
  const headingClass = headingLevelClass(styles, level);
  ranges.push(
    Decoration.line({ class: [styles.heading, headingClass].filter(Boolean).join(' ') }).range(
      state.doc.lineAt(node.from).from
    )
  );

  const marker = node.node.getChild('HeaderMark');
  if (!marker) {
    return;
  }
  // The single space between `#` and the heading text reads as part of the marker, not the content.
  const hideTo = state.sliceDoc(marker.to, marker.to + 1) === ' ' ? marker.to + 1 : marker.to;
  hide(marker.from, hideTo);
}

// Links have no dedicated "edit" UI to change an existing URL, so hiding the markup unconditionally
// would make the target permanently invisible and unreachable through this editor — the reveal-near-
// cursor rule below (shared with bold/italic/code/strikethrough) is the only way to get at it.
function linkDecorations(
  node: SyntaxNodeRef,
  reveal: boolean,
  styles: MarkdownEditorStyles,
  ranges: Array<Range<Decoration>>,
  hide: Hide
) {
  const linkMarks: SyntaxNode[] = [];
  let url: SyntaxNode | undefined;
  for (let child = node.node.firstChild; child; child = child.nextSibling) {
    if (child.name === 'LinkMark') {
      linkMarks.push(child);
    } else if (child.name === 'URL') {
      url = child;
    }
  }

  // A well-formed `[text](url)` has exactly the four marks below; anything else is a link the parser
  // couldn't fully resolve (still being typed), and is left alone rather than mis-decorated.
  if (linkMarks.length < 2) {
    return;
  }

  const [open, close] = linkMarks;
  ranges.push(Decoration.mark({ class: styles.link }).range(open.to, close.from));

  if (reveal) {
    return;
  }

  for (const mark of linkMarks) {
    hide(mark.from, mark.to);
  }
  if (url) {
    hide(url.from, url.to);
  }
}

function blockquoteDecorations(
  node: SyntaxNodeRef,
  state: EditorState,
  styles: MarkdownEditorStyles,
  ranges: Array<Range<Decoration>>,
  hide: Hide
) {
  const fromLine = state.doc.lineAt(node.from).number;
  const toLine = state.doc.lineAt(node.to).number;
  for (let n = fromLine; n <= toLine; n++) {
    ranges.push(Decoration.line({ class: styles.blockquoteLine }).range(state.doc.line(n).from));
  }

  for (let child = node.node.firstChild; child; child = child.nextSibling) {
    if (child.name === 'QuoteMark') {
      // Matches headingDecorations: the space after `>` reads as part of the marker, not the quoted
      // text, so leaving it visible would show up as a stray leading space once `>` itself is hidden.
      const hideTo = state.sliceDoc(child.to, child.to + 1) === ' ' ? child.to + 1 : child.to;
      hide(child.from, hideTo);
    }
  }
}

// Ordinary list markers stay visible. Task items replace theirs with the checkbox below,
// but share the same indentation and spacing.
function listItemDecorations(
  node: SyntaxNodeRef,
  state: EditorState,
  styles: MarkdownEditorStyles,
  ranges: Array<Range<Decoration>>
) {
  const fromLine = state.doc.lineAt(node.from).number;
  const toLine = state.doc.lineAt(node.to).number;
  for (let n = fromLine; n <= toLine; n++) {
    ranges.push(Decoration.line({ class: styles.listItemLine }).range(state.doc.line(n).from));
  }
}

const HEADING_NODE_PATTERN = /^ATXHeading([1-6])$/;

export interface BuiltDecorations {
  /** Everything rendered: marks, hidden markers, and line decorations. */
  decorations: DecorationSet;
  /**
   * The hidden-marker ranges only, fed into `EditorView.atomicRanges` — without this, the cursor can
   * still land between the characters of a hidden marker even though nothing is rendered there, which
   * looks like formatting toggling on its own as the caret is moved or clicked near it.
   */
  hidden: DecorationSet;
}

/** Exported so tests can inspect the resulting DecorationSet directly against a real parsed doc. */
export function buildDecorations(state: EditorState, styles: MarkdownEditorStyles): BuiltDecorations {
  const tree = syntaxTree(state);
  const { main } = state.selection;
  const ranges: Array<Range<Decoration>> = [];
  const hiddenRanges: Array<Range<Decoration>> = [];

  const hide: Hide = (from, to) => {
    ranges.push(Decoration.replace({}).range(from, to));
    hiddenRanges.push(Decoration.replace({}).range(from, to));
  };

  tree.iterate({
    enter(node) {
      const headingMatch = HEADING_NODE_PATTERN.exec(node.name);

      if (headingMatch) {
        headingDecorations(node, Number(headingMatch[1]), state, styles, ranges, hide);
      } else if (node.name === BOLD_NODE) {
        wrappedMarkDecorations(
          node,
          'EmphasisMark',
          styles.bold,
          overlapsSelection(main, node.from, node.to),
          ranges,
          hide
        );
      } else if (node.name === ITALIC_NODE) {
        wrappedMarkDecorations(
          node,
          'EmphasisMark',
          styles.italic,
          overlapsSelection(main, node.from, node.to),
          ranges,
          hide
        );
      } else if (node.name === INLINE_CODE_NODE) {
        wrappedMarkDecorations(
          node,
          'CodeMark',
          styles.inlineCode,
          overlapsSelection(main, node.from, node.to),
          ranges,
          hide
        );
      } else if (node.name === STRIKETHROUGH_NODE) {
        wrappedMarkDecorations(
          node,
          'StrikethroughMark',
          styles.strikethrough,
          overlapsSelection(main, node.from, node.to),
          ranges,
          hide
        );
      } else if (node.name === LINK_NODE) {
        linkDecorations(node, overlapsSelection(main, node.from, node.to), styles, ranges, hide);
      } else if (node.name === 'Blockquote') {
        blockquoteDecorations(node, state, styles, ranges, hide);
      } else if (node.name === 'TaskMarker') {
        const label = state.sliceDoc(node.to, state.doc.lineAt(node.to).to).trim();
        const widget = new TaskCheckboxWidget(state.sliceDoc(node.from + 1, node.to - 1).toLowerCase() === 'x', label);
        ranges.push(Decoration.replace({ widget }).range(node.from, node.to));
        hiddenRanges.push(Decoration.replace({}).range(node.from, node.to));
      } else if (node.name === 'ListItem') {
        const listMark = node.node.getChild('ListMark');
        // Bullet tasks hide their mark: the checkbox replaces it. Ordered tasks keep theirs
        // visible, so a numbered checklist still reads as numbered in the preview.
        if (node.node.getChild('Task') && listMark && node.node.parent?.name === 'BulletList') {
          hide(listMark.from, listMark.to + 1);
        }
        listItemDecorations(node, state, styles, ranges);
      }
      // Deliberately out of scope for now: HorizontalRule, FencedCode, and GFM tables (the base
      // markdown parser this editor uses doesn't include the table extension). Add a case above and a
      // matching style if any of these get picked up as a V2 for this editor.
    },
  });

  return { decorations: Decoration.set(ranges, true), hidden: Decoration.set(hiddenRanges, true) };
}

export interface MarkdownEditorStyles {
  heading: string;
  heading1: string;
  heading2: string;
  heading3: string;
  heading4: string;
  heading5: string;
  heading6: string;
  bold: string;
  italic: string;
  inlineCode: string;
  strikethrough: string;
  link: string;
  blockquoteLine: string;
  listItemLine: string;
}

/**
 * Mirrors MarkdownCell's own not-editing styles (getStyles in MarkdownCell.tsx) so entering and
 * leaving edit mode doesn't change how the cell reads — same theme numbers, same look, just live
 * instead of static.
 */
function buildEditorStyles(theme: GrafanaTheme2): { theme: Extension; classes: MarkdownEditorStyles } {
  const classes: MarkdownEditorStyles = {
    heading: 'cm-md-heading',
    heading1: 'cm-md-h1',
    heading2: 'cm-md-h2',
    heading3: 'cm-md-h3',
    heading4: 'cm-md-h4',
    heading5: 'cm-md-h5',
    heading6: 'cm-md-h6',
    bold: 'cm-md-bold',
    italic: 'cm-md-italic',
    inlineCode: 'cm-md-inline-code',
    strikethrough: 'cm-md-strikethrough',
    link: 'cm-md-link',
    blockquoteLine: 'cm-md-blockquote-line',
    listItemLine: 'cm-md-list-item-line',
  };

  const themeExtension = EditorView.theme({
    '&': {
      backgroundColor: 'transparent',
      color: theme.colors.text.primary,
      fontFamily: theme.typography.fontFamily,
      fontSize: theme.typography.body.fontSize,
    },
    // @codemirror/view's own base theme hardcodes `.cm-scroller { fontFamily: 'monospace' }` for
    // every editor unconditionally — this is a document, not code, so it needs its own override to
    // read in the same proportional font MarkdownCell.tsx's static (non-editing) render uses.
    '.cm-scroller': {
      fontFamily: theme.typography.fontFamily,
    },
    '.cm-md-task-checkbox input': {
      width: '1em',
      height: '1em',
      margin: 0,
      marginInlineEnd: theme.spacing(0.5),
      verticalAlign: 'middle',
      transform: 'translateY(-1px)',
      cursor: 'pointer',
    },
    '.cm-content': {
      caretColor: theme.colors.text.primary,
      padding: 0,
    },
    '.cm-cursor, .cm-dropCursor': {
      borderLeftColor: theme.colors.text.primary,
    },
    '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
      backgroundColor: `${theme.colors.action.selected} !important`,
    },
    // @codemirror/view's own base theme (bundled unconditionally, independent of this theme entirely)
    // gives every focused editor a hardcoded `outline: 1px dotted #212121` "so a focused editor is
    // visually distinct" — reasonable for a bare code editor, wrong here, where a notebook cell reads
    // as part of a document rather than a boxed input. CodeEditor.tsx's own generic theme overrides
    // this the same way (with Grafana's focus ring instead); this cell just goes bare.
    '&.cm-focused': {
      outline: 'none',
    },
    // highlightActiveLine (part of basicSetup) carries no styling of its own — the visible highlight
    // comes from @codemirror/view's own baseTheme (`&light .cm-activeLine`/`&dark ...`), which sits
    // beneath this theme and shows through for any selector this theme doesn't itself define. A
    // notebook cell has nothing that needs to stand out as "the active line" the way a code editor
    // does, so this is transparent rather than given its own subtler color.
    '.cm-activeLine, .cm-activeLineGutter': {
      backgroundColor: 'transparent',
    },
    // Shown only once the cell actually has the caret — an unfocused "Type to start writing" reads as
    // a document's own idle state, where a permanently visible one looks like leftover placeholder
    // copy on an inert block.
    '.cm-placeholder': {
      visibility: 'hidden',
    },
    '&.cm-focused .cm-placeholder': {
      visibility: 'visible',
    },
    [`.${classes.heading1}`]: headingStyles(theme.typography.h1),
    [`.${classes.heading2}`]: headingStyles(theme.typography.h2),
    [`.${classes.heading3}`]: headingStyles(theme.typography.h3),
    [`.${classes.heading4}`]: headingStyles(theme.typography.h4),
    [`.${classes.heading5}`]: headingStyles(theme.typography.h5),
    [`.${classes.heading6}`]: headingStyles(theme.typography.h6),
    [`.${classes.bold}`]: {
      fontWeight: theme.typography.fontWeightBold,
    },
    [`.${classes.heading1} .${classes.bold}`]: { fontWeight: headingBoldWeight(theme.typography.h1, theme.typography) },
    [`.${classes.heading2} .${classes.bold}`]: { fontWeight: headingBoldWeight(theme.typography.h2, theme.typography) },
    [`.${classes.heading3} .${classes.bold}`]: { fontWeight: headingBoldWeight(theme.typography.h3, theme.typography) },
    [`.${classes.heading4} .${classes.bold}`]: { fontWeight: headingBoldWeight(theme.typography.h4, theme.typography) },
    [`.${classes.heading5} .${classes.bold}`]: { fontWeight: headingBoldWeight(theme.typography.h5, theme.typography) },
    [`.${classes.heading6} .${classes.bold}`]: { fontWeight: headingBoldWeight(theme.typography.h6, theme.typography) },
    [`.${classes.italic}`]: {
      fontStyle: 'italic',
    },
    [`.${classes.strikethrough}`]: {
      textDecoration: 'line-through',
    },
    [`.${classes.inlineCode}`]: {
      background: theme.colors.background.secondary,
      borderRadius: theme.shape.radius.default,
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.bodySmall.fontSize,
      padding: '0 4px',
    },
    [`.${classes.link}`]: {
      color: theme.colors.text.link,
      textDecoration: 'underline',
    },
    [`.${classes.blockquoteLine}`]: {
      borderLeft: `3px solid ${theme.colors.border.strong}`,
      paddingLeft: '8px',
      color: theme.colors.text.secondary,
    },
    [`.${classes.listItemLine}`]: {
      paddingLeft: '2px',
    },
  });

  return { theme: themeExtension, classes };
}

/** `Mod-` is CM6's platform-aware modifier (Cmd on macOS, Ctrl elsewhere). */
function buildKeymap(): readonly KeyBinding[] {
  return [
    {
      key: 'Space',
      run: (view) => {
        const { state } = view;
        const { main } = state.selection;
        if (!main.empty || state.readOnly || view.composing) {
          return false;
        }
        const line = state.doc.lineAt(main.head);
        const prefix = state.sliceDoc(line.from, main.head);
        if (
          !/^[ \t]*\[\]$/.test(prefix) ||
          findEnclosingMarkNode(syntaxTree(state), main.head, ['FencedCode', 'CodeBlock', 'InlineCode'])
        ) {
          return false;
        }
        view.dispatch({
          changes: { from: main.head - 2, to: main.head, insert: '- [ ] ' },
          selection: { anchor: main.head + 4 },
          userEvent: 'input',
        });
        return true;
      },
    },
    {
      key: 'Mod-b',
      run: (view) => {
        toggleInlineMark(view, 'bold');
        return true;
      },
    },
    {
      key: 'Mod-i',
      run: (view) => {
        toggleInlineMark(view, 'italic');
        return true;
      },
    },
  ];
}

export interface MarkdownLivePreview {
  /**
   * Pass as InternalCodeMirrorEditor's dedicated `theme` prop, not layered into `extensions` — see the
   * comment inside buildEditorStyles for why a layered theme can't reliably win against the default.
   */
  theme: Extension;
  /** Pass as InternalCodeMirrorEditor's `extensions` prop, alongside anything else (e.g. a focus request). */
  extensions: Extension;
}

/**
 * Live preview for a markdown editor: hides `**`/`#`/etc. markers and applies the corresponding
 * formatting inline, based on the markdown syntax tree — except where the cursor currently sits.
 * Bold/italic/code/strikethrough/links all reveal their raw markup while the selection overlaps them
 * (see `overlapsSelection`), so editing right at a marker's boundary is just normal text editing —
 * CM6's own Backspace/typing/IME handling, no special-casing needed — rather than fighting a hidden,
 * atomic marker that renders zero-width but still occupies real document positions. Storage is
 * unaffected: this is purely a view-layer decoration over the same plain markdown string CodeCell-style
 * editors already use, plus the Cmd+B/Cmd+I keymap for toggling bold/italic.
 */
export function markdownLivePreview(theme: GrafanaTheme2): MarkdownLivePreview {
  const { theme: themeExtension, classes } = buildEditorStyles(theme);

  const decorationPlugin = ViewPlugin.fromClass(
    class {
      decorations: DecorationSet;
      hidden: DecorationSet;

      constructor(view: EditorView) {
        ({ decorations: this.decorations, hidden: this.hidden } = buildDecorations(view.state, classes));
      }

      update(update: ViewUpdate) {
        if (update.docChanged || update.selectionSet || update.viewportChanged) {
          ({ decorations: this.decorations, hidden: this.hidden } = buildDecorations(update.state, classes));
        }
      }
    },
    { decorations: (plugin) => plugin.decorations }
  );

  return {
    theme: themeExtension,
    extensions: [
      // Bundled in here rather than exposed as a second thing MarkdownCell.tsx has to remember to
      // include — the language and the live preview built on top of its syntax tree are one cohesive
      // unit, not two independent concerns.
      markdownLanguageSupport,
      decorationPlugin,
      // Makes CM6 skip over a hidden marker in one step (cursor movement, clicks, deletion) rather
      // than treating its characters as ordinary, just invisible, text — see BuiltDecorations.hidden.
      // Only ever applies to markers that are actually hidden: a marker revealed near the cursor (see
      // this function's own doc comment) isn't in `hidden` at all, so typing/backspacing through it
      // behaves like plain text with no atomic-range interference.
      EditorView.atomicRanges.of((view) => view.plugin(decorationPlugin)?.hidden ?? Decoration.none),
      keymap.of(buildKeymap()),
    ],
  };
}
