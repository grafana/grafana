import { useCallback, useEffect, useRef } from 'react';

import { type MonacoEditor } from '@grafana/ui';

import { highlightJsonBrackets } from './bracketHighlighting';

/** Release diff editors as they close, and refresh decorations when the Grafana theme changes. */
export function useBracketHighlighting(colors: string[], activeClass: string) {
  const editors = useRef(new Map<MonacoEditor, { clear: () => void; release: () => void }>());

  useEffect(() => {
    for (const [editor, entry] of editors.current) {
      entry.clear();
      entry.clear = highlightJsonBrackets(editor, colors, activeClass);
    }
  }, [colors, activeClass]);

  useEffect(() => {
    const mounted = editors.current;
    return () => {
      for (const entry of mounted.values()) {
        entry.clear();
        entry.release();
      }
      mounted.clear();
    };
  }, []);

  return useCallback(
    (editor: MonacoEditor) => {
      if (editors.current.has(editor)) {
        return;
      }
      const listener = editor.onDidDispose(() => {
        editors.current.get(editor)?.clear();
        editors.current.delete(editor);
        listener.dispose();
      });
      editors.current.set(editor, {
        clear: highlightJsonBrackets(editor, colors, activeClass),
        release: () => listener.dispose(),
      });
    },
    [colors, activeClass]
  );
}
