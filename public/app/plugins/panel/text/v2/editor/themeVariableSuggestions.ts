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

export function renderThemeCSS(source: string, theme: GrafanaTheme2): string {
  return source.replace(/\$\{__theme((?:\.\w+)+)\}/g, (token, path: string) => {
    let value: unknown = theme;
    for (const key of path.slice(1).split('.')) {
      if (
        !value ||
        (typeof value !== 'object' && typeof value !== 'function') ||
        !Object.prototype.propertyIsEnumerable.call(value, key)
      ) {
        return token;
      }
      value = Reflect.get(value, key);
    }
    return typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean' ? String(value) : token;
  });
}
