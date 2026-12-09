import { lintGutter, linter } from '@codemirror/lint';
import { useState } from 'react';
import { useDebounce } from 'react-use';

import { t } from '@grafana/i18n';
import { InternalCodeMirrorEditor as CodeMirrorEditor } from '@grafana/ui/internal';

export type ScriptFile = 'beforeRender';

const scriptExtensions = [
  lintGutter(),
  linter(
    async (view) => {
      const source = view.state.doc.toString();
      const { beforeRenderDiagnostic } = await import('../beforeRenderSyntax');
      const diagnostic = beforeRenderDiagnostic(source);
      return diagnostic ? [{ ...diagnostic, severity: 'error' as const }] : [];
    },
    { delay: 150 }
  ),
];

export function QuickJSFileEditor({
  file,
  value,
  onChange,
}: {
  file: ScriptFile;
  value: string;
  onChange: (file: ScriptFile, value: string) => void;
}) {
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
      aria-label={t('textng.editor.before-render-file', 'Before render TS/JS')}
      language="typescript"
      extensions={scriptExtensions}
      lineWrapping
      height="100%"
    />
  );
}
