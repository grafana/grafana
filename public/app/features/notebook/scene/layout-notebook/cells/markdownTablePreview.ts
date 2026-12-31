import { Prec, StateEffect, StateField, type EditorState, type Range } from '@codemirror/state';
import { Decoration, type DecorationSet, EditorView, keymap, WidgetType } from '@codemirror/view';
import { Lexer } from 'marked';

import { renderTextPanelMarkdown } from '@grafana/data';

class TableWidget extends WidgetType {
  constructor(private readonly source: string) {
    super();
  }

  eq(other: TableWidget) {
    return this.source === other.source;
  }

  toDOM(view: EditorView) {
    const wrapper = view.dom.ownerDocument.createElement('div');
    wrapper.className = 'markdown-html cm-md-table';
    wrapper.innerHTML = renderTextPanelMarkdown(this.source);
    wrapper.addEventListener('click', (event) => {
      if (!(event.target instanceof Element) || event.target.closest('a')) {
        return;
      }
      const row = event.target.closest('tr');
      const first = view.state.doc.lineAt(view.posAtDOM(wrapper)).number;
      // The divider is a source line but has no rendered row.
      const line = first + (row && row.rowIndex > 0 ? row.rowIndex + 1 : 0);
      view.dispatch({ selection: { anchor: view.state.doc.line(line).from }, scrollIntoView: true });
      view.focus();
    });
    return wrapper;
  }
}

// Use the reader's lexer. Lezer misses tables with spaces after the divider's final pipe.
// Multi-line replacements must be provided directly to CodeMirror, before it computes the viewport.
function tableDecorations(state: EditorState): DecorationSet {
  const text = state.doc.toString();
  if (!text.includes('|')) {
    return Decoration.none;
  }

  const ranges: Array<Range<Decoration>> = [];
  let from = 0;
  for (const token of Lexer.lex(text, { gfm: true })) {
    if (token.type === 'table') {
      const source = token.raw.replace(/\n+$/, '');
      ranges.push(
        Decoration.replace({ block: true, widget: new TableWidget(source) }).range(from, from + source.length)
      );
    }
    from += token.raw.length;
  }
  return Decoration.set(ranges);
}

const tables = StateField.define({
  create: tableDecorations,
  update: (previous, tr) => (tr.docChanged ? tableDecorations(tr.state) : previous),
});

// CodeMirror skips block widgets on vertical movement. Enter the nearest source row
// before the notebook's boundary keymap can move focus to a different cell.
function enterTable(view: EditorView, forward: boolean) {
  const { state } = view;
  const cursor = state.selection.main;
  const previews = state.field(tables);
  if (!previews.size || !cursor.empty || state.selection.ranges.length > 1) {
    return false;
  }
  const line = state.doc.lineAt(cursor.head);
  const edge = forward ? line.to : line.from;
  const anchor = edge + (forward ? 1 : -1);
  const table = previews.iter(anchor);
  if (!table.value || (forward ? table.from : table.to) !== anchor) {
    return false;
  }
  if (view.moveToLineBoundary(cursor, forward).head !== edge) {
    return false;
  }
  view.dispatch({ selection: { anchor }, scrollIntoView: true, userEvent: 'select' });
  return true;
}

const focusChanged = StateEffect.define<boolean>();
const focused = StateField.define({
  create: () => false,
  update(previous, tr) {
    for (const effect of tr.effects) {
      if (effect.is(focusChanged)) {
        return effect.value;
      }
    }
    return previous;
  },
});

export const markdownTablePreview = [
  tables,
  focused,
  Prec.highest(
    keymap.of([
      { key: 'ArrowUp', run: (view) => enterTable(view, false) },
      { key: 'ArrowDown', run: (view) => enterTable(view, true) },
    ])
  ),
  EditorView.focusChangeEffect.of((_, focus) => focusChanged.of(focus)),
  EditorView.decorations.compute([tables, focused, 'selection'], (state) => {
    const previews = state.field(tables);
    if (!state.field(focused) || !previews.size) {
      return previews;
    }
    return previews.update({
      filter: (from, to) => !state.selection.ranges.some((range) => range.from <= to && range.to >= from),
    });
  }),
];
