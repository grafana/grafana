import { type FieldKind, type SettingsField } from '../model';

const MAX_RADIO_OPTIONS = 3;
const MAX_RADIO_LABEL_CHARACTERS = 40;

/**
 * Radio buttons sit in one row, so they only work for a few short choices. Anything longer becomes a select,
 * which also stays readable on narrow screens.
 */
export function effectiveKind(field: SettingsField): FieldKind {
  if (field.kind !== 'radio') {
    return field.kind;
  }
  const options = field.options ?? [];
  const characters = options.reduce((sum, option) => sum + option.label.length, 0);
  return options.length > MAX_RADIO_OPTIONS || characters > MAX_RADIO_LABEL_CHARACTERS ? 'select' : 'radio';
}

/**
 * Widgets whose focusable element can be the target of a `<label for>`. A plugin component gets the id to put on
 * its own input.
 */
export function hasLabelableInput(kind: FieldKind): boolean {
  return kind !== 'status' && kind !== 'kv-list' && kind !== 'code' && kind !== 'radio';
}
