import { waitFor } from '@testing-library/react';
import { editor, languages } from 'monaco-editor';
import 'monaco-editor/esm/vs/language/json/monaco.contribution';

import { jsonEditorOptions } from './jsonEditorOptions';

it('colors structural JSON brackets after tokenization and edits, excluding brackets inside strings', async () => {
  // Exercise the real tokenizer: mocking Monaco would hide a regression in the dependency patch.
  const modeConfiguration = languages.json.jsonDefaults.modeConfiguration;
  languages.json.jsonDefaults.setModeConfiguration({ tokens: true });
  const model = editor.createModel('{"a":["{\\\"[",{}]}', 'json');
  const instance = editor.create(document.createElement('div'), { model, ...jsonEditorOptions });
  const bracketColumns = () =>
    model
      .getDecorationsInRange(model.getFullModelRange())
      .filter(({ id }) => id.startsWith('bracket'))
      .map(({ range }) => range.startColumn);

  try {
    await waitFor(() => expect(bracketColumns()).toEqual([1, 6, 14, 15, 16, 17]));
    model.setValue('{"a":[]}');
    await waitFor(() => expect(bracketColumns()).toEqual([1, 6, 7, 8]));
    model.setValue('{"a":[');
    await waitFor(() => expect(bracketColumns()).toEqual([1, 6]));
  } finally {
    instance.dispose();
    model.dispose();
    languages.json.jsonDefaults.setModeConfiguration(modeConfiguration);
  }
});
