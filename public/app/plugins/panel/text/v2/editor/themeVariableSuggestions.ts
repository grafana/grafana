import { type GrafanaTheme2, VariableOrigin, type VariableSuggestion } from '@grafana/data';

export function getThemeVariableSuggestions(theme: GrafanaTheme2): VariableSuggestion[] {
  const suggestions: VariableSuggestion[] = [];

  const visit = (value: unknown, path: string) => {
    if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
      suggestions.push({ value: path, label: path, documentation: String(value), origin: VariableOrigin.BuiltIn });
    } else if (value && (typeof value === 'object' || typeof value === 'function')) {
      for (const [key, child] of Object.entries(value)) {
        if (/^\w+$/.test(key)) {
          visit(child, `${path}.${key}`);
        }
      }
    }
  };

  visit(theme, '__theme');
  return suggestions;
}
