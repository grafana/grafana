import { useState } from 'react';

import { CodeMirrorEditor, type CodeMirrorEditorProps } from '@grafana/ui/unstable';

type Props = Pick<CodeMirrorEditorProps, 'language' | 'basicSetup'> & {
  value: string;
  onCommit: (value: string) => void;
  'aria-label': string;
};

export function QueryContentEditor({ value, onCommit, ...editorProps }: Props) {
  const [draft, setDraft] = useState(value);
  const [prevValue, setPrevValue] = useState(value);
  if (value !== prevValue) {
    setPrevValue(value);
    setDraft(value);
  }

  return (
    <div ref={blurOnEscape}>
      <CodeMirrorEditor
        {...editorProps}
        value={draft}
        onChange={setDraft}
        onBlur={onCommit}
        onSave={onCommit}
        height="300px"
      />
    </div>
  );
}

function blurOnEscape(element: HTMLDivElement) {
  element.addEventListener('keydown', onEscape);
  return () => element.removeEventListener('keydown', onEscape);
}

function onEscape(event: KeyboardEvent) {
  if (event.key !== 'Escape') {
    return;
  }
  event.stopPropagation();
  if (!event.defaultPrevented && !event.isComposing && event.target instanceof HTMLElement) {
    event.target.blur();
  }
}
