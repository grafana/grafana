import { CompletionContext } from '@codemirror/autocomplete';
import { EditorState } from '@codemirror/state';

import { createTheme } from '@grafana/data';

import { createVariableCompletionSource } from '../../../../../../../packages/grafana-ui/src/components/CodeMirror/variableCompletion';

import { getThemeVariableSuggestions, renderThemeCSS } from './themeVariableSuggestions';
import { variableCompletionOptions } from './variableCompletion';

it('completes theme paths in CSS and includes numeric properties on theme functions', () => {
  const theme = createTheme();
  const suggestions = getThemeVariableSuggestions(theme);
  expect(suggestions).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ value: '__theme.colors.text.primary', documentation: theme.colors.text.primary }),
      expect.objectContaining({ value: '__theme.spacing.gridSize', documentation: '8' }),
    ])
  );
  expect(suggestions.some(({ value }) => value === '__theme.colors' || value === '__theme.spacing')).toBe(false);

  const doc = 'p { color: ${__theme.colors.text.';
  const result = createVariableCompletionSource(
    suggestions,
    variableCompletionOptions
  )(new CompletionContext(EditorState.create({ doc }), doc.length, false));
  expect(result?.options.map(({ label }) => label)).toContain('${__theme.colors.text.primary}');
  expect(result?.from).toBe(11);
});

it('expands theme values and leaves dashboard variables literal in CSS', () => {
  const theme = createTheme();
  expect(renderThemeCSS('${__theme.colors.text.primary} $style ${style:raw}', theme)).toBe(
    theme.colors.text.primary + ' $style ${style:raw}'
  );
});
