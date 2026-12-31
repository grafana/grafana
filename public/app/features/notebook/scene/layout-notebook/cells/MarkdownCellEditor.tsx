import { insertNewlineContinueMarkup, insertNewlineContinueMarkupCommand } from '@codemirror/lang-markdown';
import { syntaxTree } from '@codemirror/language';
import { Prec, type Extension } from '@codemirror/state';
import { keymap, type KeyBinding, type EditorView } from '@codemirror/view';
import { useEffect, useMemo, useRef, useState } from 'react';

import { t } from '@grafana/i18n';
import { useTheme2 } from '@grafana/ui';
import { InternalCodeMirrorEditor } from '@grafana/ui/internal';
import { type CellContentKind } from 'app/features/notebook/types';

import { MarkdownFormatToolbar } from './MarkdownFormatToolbar';
import { backspaceKeymap, navigationKeymap, scrollMarginExtension } from './focusExtension';
import {
  emptyOrderedTaskMarkerRange,
  enclosingListKind,
  followingOrderedTaskRenumber,
  markdownLivePreview,
  newlineInsertionPoint,
  nextListContinuation,
  nextOrderedTaskContinuation,
} from './markdownLivePreview';

const continueChecklistMarkup = insertNewlineContinueMarkupCommand({ nonTightLists: false });

function continueChecklist(view: EditorView) {
  const { state } = view;
  if (state.selection.main.empty) {
    const pos = state.selection.main.head;
    const insertAt = newlineInsertionPoint(syntaxTree(state), pos);

    // Enter on an empty numbered task (`2. [ ] ` with nothing after it) leaves the list:
    // CodeMirror's markup command counts the checkbox as content there and would continue
    // the number instead, so clear the item's markers here.
    const emptyTask = emptyOrderedTaskMarkerRange(state, pos);
    if (emptyTask !== undefined) {
      view.dispatch({
        changes: { from: emptyTask.from, to: emptyTask.to, insert: '' },
        selection: { anchor: emptyTask.from },
        scrollIntoView: true,
      });
      return true;
    }

    // CodeMirror's markup continuation drops the checkbox when it continues a numbered task
    // (`1. [x] First` becomes `2. `), so insert the continuation for those here instead.
    const marker = nextOrderedTaskContinuation(state, pos);
    if (marker !== undefined) {
      view.dispatch({
        changes: [{ from: insertAt, insert: '\n' + marker }, ...followingOrderedTaskRenumber(state, pos)],
        selection: { anchor: insertAt + 1 + marker.length },
        scrollIntoView: true,
      });
      return true;
    }

    if (insertAt !== pos) {
      view.dispatch({ selection: { anchor: insertAt } });
    }
  }
  return continueChecklistMarkup(view);
}

const EDIT_SETUP = {
  lineNumbers: false,
  foldGutter: false,
  history: false,
  syntaxHighlighting: false,
};

export interface MarkdownCellEditorProps {
  content: CellContentKind;
  onChange: (content: CellContentKind) => void;
  placeholder?: string;
  onSubmit?: (remainder: string, marker?: string) => void;
  /** ArrowUp/ArrowDown once the caret has nowhere further to go inside this cell. See navigationKeymap. */
  onNavigate?: (direction: 'up' | 'down') => void;
  /** Backspace on an empty document asks the layout to delete this cell and move the caret. */
  onBackspace?: () => void;
  focusExtension?: Extension[];
}

export function MarkdownCellEditor({
  content,
  onChange,
  placeholder,
  onSubmit,
  onNavigate,
  onBackspace,
  focusExtension,
}: MarkdownCellEditorProps) {
  const theme = useTheme2();
  const livePreview = useMemo(() => markdownLivePreview(theme), [theme]);
  const scrollMargin = useMemo(() => scrollMarginExtension(theme), [theme]);

  const editorContainerRef = useRef<HTMLDivElement>(null);

  const contentText = content.kind === 'Markdown' ? content.spec.text : '';
  const [text, setText] = useState(contentText);
  const [prevContentText, setPrevContentText] = useState(contentText);
  if (contentText !== prevContentText) {
    setText(contentText);
    setPrevContentText(contentText);
  }

  const onSubmitRef = useRef(onSubmit);
  const onNavigateRef = useRef(onNavigate);
  const onBackspaceRef = useRef(onBackspace);
  useEffect(() => {
    onSubmitRef.current = onSubmit;
    onNavigateRef.current = onNavigate;
    onBackspaceRef.current = onBackspace;
  });

  const hasOnSubmit = Boolean(onSubmit);
  const enterExt = useMemo(() => {
    const bindings: KeyBinding[] = [
      {
        key: 'Shift-Enter',
        run: (view) => {
          const pos = view.state.selection.main.head;
          const tree = syntaxTree(view.state);
          const insertAt = newlineInsertionPoint(tree, pos);

          // continueChecklist also owns the empty numbered task exit, and a nested empty task
          // folded into a plain bullet item is classified as that item, not as a checklist, so
          // route by the exit range too or that exit never happens.
          if (enclosingListKind(tree, pos) === 'checklist' || emptyOrderedTaskMarkerRange(view.state, pos)) {
            return continueChecklist(view);
          }

          if (enclosingListKind(tree, pos)) {
            const marker = nextListContinuation(view.state, pos);
            if (marker === undefined) {
              return insertNewlineContinueMarkup(view);
            }
            view.dispatch({
              changes: { from: insertAt, insert: '\n' + marker },
              selection: { anchor: insertAt + 1 + marker.length },
              scrollIntoView: true,
            });
            return true;
          }

          if (insertAt === pos) {
            return false;
          }
          view.dispatch({
            changes: { from: insertAt, insert: '\n' },
            selection: { anchor: insertAt + 1 },
            scrollIntoView: true,
          });
          return true;
        },
      },
    ];

    if (hasOnSubmit) {
      bindings.push({
        key: 'Enter',
        run: (view) => {
          const { state } = view;
          const pos = state.selection.main.head;
          const tree = syntaxTree(state);

          if (enclosingListKind(tree, pos) === 'checklist' || emptyOrderedTaskMarkerRange(state, pos)) {
            return continueChecklist(view);
          }

          let marker: string | undefined;
          if (enclosingListKind(tree, pos)) {
            marker = nextListContinuation(state, pos);
            if (marker === undefined) {
              return false;
            }
          }

          const splitAt = newlineInsertionPoint(tree, pos);

          const remainder = state.sliceDoc(splitAt, state.doc.length);
          if (remainder) {
            view.dispatch({ changes: { from: splitAt, to: state.doc.length } });
          }

          onSubmitRef.current?.(remainder, marker);
          return true;
        },
      });
    }

    return [Prec.highest(keymap.of(bindings))];
  }, [hasOnSubmit]);

  // Same ref-backed pattern as onSubmitRef above: onNavigate's identity changes every render, but
  // whether this cell has the behavior at all doesn't.
  const hasOnNavigate = Boolean(onNavigate);
  const navigateExt = useMemo(() => {
    if (!hasOnNavigate) {
      return [];
    }
    return navigationKeymap((direction) => onNavigateRef.current?.(direction));
  }, [hasOnNavigate]);

  const hasOnBackspace = Boolean(onBackspace);
  const backspaceExt = useMemo(() => {
    if (!hasOnBackspace) {
      return [];
    }
    return backspaceKeymap(() => onBackspaceRef.current?.());
  }, [hasOnBackspace]);

  if (content.kind !== 'Markdown') {
    return null;
  }

  return (
    <div ref={editorContainerRef}>
      <InternalCodeMirrorEditor
        value={text}
        height="auto"
        lineWrapping
        basicSetup={EDIT_SETUP}
        // Tab leaves the cell instead of indenting. CodeMirror binds Tab to indent by default,
        // which holds the keyboard inside the editor with no way out.
        indentWithTab={false}
        placeholder={placeholder}
        theme={livePreview.theme}
        extensions={[
          livePreview.extensions,
          scrollMargin,
          ...enterExt,
          ...navigateExt,
          ...backspaceExt,
          ...(focusExtension ?? []),
        ]}
        aria-label={t('notebook.cell.markdown.aria-label-editor', 'Markdown')}
        onChange={(value) => {
          setText(value);
          setPrevContentText(value);
          onChange({ kind: 'Markdown', spec: { ...content.spec, text: value } });
        }}
      />
      <MarkdownFormatToolbar editorContainerRef={editorContainerRef} />
    </div>
  );
}
