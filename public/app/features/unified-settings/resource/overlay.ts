/* Issue messages are diagnostics for developers (console, tests), not user interface text. */
/* eslint-disable @grafana/i18n/no-untranslated-strings */
import { type SettingsIssue } from '../schema';
import { createRecord, getOwn, isObject, setOwn } from '../schema/paths';
import { type SettingsJsonSchema, type SettingsResourceUi } from '../types';

/** What an overlay may set on a field: how it is shown, never what the server stores or accepts */
const PRESENTATION_KEYS = ['title', 'description', 'examples'];
const CHOICE_KEYS = ['oneOf', 'enum'];

function choiceValue(entry: unknown): unknown {
  return isObject(entry) ? entry.const : entry;
}

/** The values the kind accepts, when it restricts them at all */
function allowedValues(node: Record<string, unknown>): unknown[] | undefined {
  if (Array.isArray(node.enum)) {
    return node.enum;
  }
  return Array.isArray(node.oneOf) ? node.oneOf.map(choiceValue) : undefined;
}

function mergeField(
  key: string,
  base: Record<string, unknown>,
  overlay: Record<string, unknown>,
  issues: SettingsIssue[]
): Record<string, unknown> {
  const merged: Record<string, unknown> = { ...base };
  const allowed = allowedValues(base);
  for (const [name, value] of Object.entries(overlay)) {
    if (name.startsWith('x-grafana-') || PRESENTATION_KEYS.includes(name)) {
      setOwn(merged, name, value);
    } else if (CHOICE_KEYS.includes(name) && Array.isArray(value)) {
      // Choices may only narrow what the kind accepts; the empty value always means "not set"
      const kept = value.filter((entry) => {
        const candidate = choiceValue(entry);
        return candidate === '' || !allowed || allowed.includes(candidate);
      });
      if (kept.length < value.length) {
        issues.push({ path: key, message: `${name} offers values the resource does not accept; they are left out` });
      }
      setOwn(merged, name, kept);
    } else {
      issues.push({ path: key, message: `The overlay may not change ${name}; ignored` });
    }
  }
  return merged;
}

function stringList(value: unknown): string[] | undefined {
  return Array.isArray(value) ? value.filter((entry): entry is string => typeof entry === 'string') : undefined;
}

/**
 * Applies a resource destination's presentation overlay to the kind's `spec` schema. The OpenAPI schema keeps the
 * data shape and validation: the overlay renames, describes, orders and hides top-level properties and may narrow
 * their choices. Hidden properties leave the form, and their `required` with them, so the form neither asks for
 * them nor writes them: the merge patch only sends keys that changed.
 */
export function applyResourceUi(
  spec: SettingsJsonSchema,
  ui: SettingsResourceUi | undefined,
  issues: SettingsIssue[]
): SettingsJsonSchema {
  if (!ui) {
    return spec;
  }
  const properties = isObject(spec.properties) ? spec.properties : {};
  const fields = isObject(ui.fields) ? ui.fields : {};
  const order = stringList(ui.order);
  const hidden = new Set(stringList(ui.hidden) ?? []);

  const named = new Set([...(order ?? []), ...Object.keys(fields), ...hidden]);
  for (const key of named) {
    if (!Object.hasOwn(properties, key)) {
      issues.push({ path: key, message: 'Not a property of the resource spec; the overlay entry is ignored' });
    }
  }

  const listed = order
    ? [...order, ...Object.keys(fields).filter((key) => !order.includes(key))]
    : Object.keys(properties);
  const visible = [...new Set(listed)].filter((key) => Object.hasOwn(properties, key) && !hidden.has(key));

  const shown = createRecord<unknown>();
  for (const key of visible) {
    const base = getOwn(properties, key);
    const overlay = getOwn(fields, key);
    setOwn(shown, key, isObject(base) && isObject(overlay) ? mergeField(key, base, overlay, issues) : base);
  }
  const required = stringList(spec.required)?.filter((key) => visible.includes(key));
  return { ...spec, properties: shown, ...(required ? { required } : {}) };
}
