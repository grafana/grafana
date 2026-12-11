import { css } from '@codemirror/lang-css';
import { lintGutter, linter } from '@codemirror/lint';
import { type Extension } from '@codemirror/state';
import { useMemo, useState } from 'react';
import { useDebounce } from 'react-use';

import { t } from '@grafana/i18n';
import { InternalCodeMirrorEditor as CodeMirrorEditor } from '@grafana/ui/internal';

export type ScriptFile = 'beforeRender' | 'afterRender' | 'customCSS';

const scriptExtensions = [
  lintGutter(),
  linter(
    async (view) => {
      const source = view.state.doc.toString();
      const { scriptDiagnostic } = await import('../scriptSyntax');
      const diagnostic = scriptDiagnostic(source);
      return diagnostic ? [{ ...diagnostic, severity: 'error' as const }] : [];
    },
    { delay: 150 }
  ),
];
const cssExtensions = [css()];

export function QuickJSFileEditor({
  file,
  filePanel,
  value,
  onChange,
}: {
  file: ScriptFile;
  filePanel: Extension;
  value: string;
  onChange: (file: ScriptFile, value: string) => void;
}) {
  const extensions = useMemo(
    () => [filePanel, ...(file === 'customCSS' ? cssExtensions : scriptExtensions)],
    [file, filePanel]
  );
  const [draft, setDraft] = useState(value);
  const [committed, setCommitted] = useState(value);
  const [previous, setPrevious] = useState(value);
  if (previous !== value) {
    setPrevious(value);
    if (committed !== value) {
      setCommitted(value);
      setDraft(value);
    }
  }
  const commit = (text: string) => {
    if (text !== committed) {
      setCommitted(text);
      onChange(file, text);
    }
  };
  useDebounce(() => commit(draft), 250, [draft]);
  return (
    <CodeMirrorEditor
      value={draft}
      onChange={setDraft}
      onBlur={commit}
      aria-label={
        file === 'beforeRender'
          ? t('textng.editor.before-render-file', 'Before render TS/JS')
          : file === 'afterRender'
            ? t('textng.editor.after-render-file', 'After render TS/JS')
            : t('textng.editor.css-file', 'CSS')
      }
      language={file === 'customCSS' ? undefined : 'typescript'}
      extensions={extensions}
      lineWrapping
      height="100%"
    />
  );
}
