import { type editor } from 'monaco-editor';

export const jsonEditorOptions = {
  bracketPairColorization: { enabled: true },
  matchBrackets: 'always',
} as const satisfies editor.IEditorOptions;
