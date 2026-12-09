import { MAX_RENDERED_ROWS } from './limits';

export const MAX_ROW_INPUTS = 8;
export const MAX_INTERACTION_TEXT_CHARS = 512;

/** One native disclosure per rendered row. Node names are authored, row indexes are assigned by the runtime. */
export interface DisclosureSnapshot {
  action?: string;
  text?: string;
  ref?: string;
  inputs?: InputValue[];
  hidden: boolean;
}

export interface InputValue {
  name: string;
  value: string;
}

export type InteractionEvent =
  | { type: 'mount'; rows: Array<DisclosureSnapshot | null>; invalid: boolean }
  | { type: 'click'; row: number }
  | ({ type: 'input'; row: number } & InputValue)
  | { type: 'tick' };

export interface RowUpdate {
  inputs?: InputValue[];
  text?: string;
  ticking?: boolean;
  row: number;
  hidden: boolean;
}

export interface RowInteractions {
  html: string[];
  inputScope?: string;
  release(): void;
  dispatch(event: InteractionEvent): RowUpdate[];
}

export function validName(value: unknown): value is string {
  return typeof value === 'string' && /^[A-Za-z][\w-]{0,63}$/.test(value);
}

function validRow(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 && value < MAX_RENDERED_ROWS;
}

function validInputs(values: unknown): values is InputValue[] {
  return (
    Array.isArray(values) &&
    values.length <= MAX_ROW_INPUTS &&
    values.every((item) => item && validName(item.name) && validText(item.value)) &&
    new Set(values.map((item) => item.name)).size === values.length
  );
}

export function isInteractionEvent(event: unknown): event is InteractionEvent {
  if (!event || typeof event !== 'object' || !('type' in event)) {
    return false;
  }
  if (event.type === 'tick') {
    return true;
  }
  if (event.type === 'input') {
    return (
      'row' in event &&
      validRow(event.row) &&
      'name' in event &&
      validName(event.name) &&
      'value' in event &&
      validText(event.value)
    );
  }
  if (event.type === 'click') {
    return 'row' in event && validRow(event.row);
  }
  return (
    event.type === 'mount' &&
    'invalid' in event &&
    typeof event.invalid === 'boolean' &&
    'rows' in event &&
    Array.isArray(event.rows) &&
    event.rows.length <= MAX_RENDERED_ROWS &&
    event.rows.every(
      (row) =>
        row === null ||
        (row &&
          (row.action === undefined || validName(row.action)) &&
          (row.text === undefined || validText(row.text)) &&
          (row.inputs === undefined || validInputs(row.inputs)) &&
          (validName(row.ref) ||
            (row.ref === undefined && row.inputs?.length && row.action === undefined && row.text === undefined)) &&
          typeof row.hidden === 'boolean')
    )
  );
}

export function validText(text: unknown): text is string {
  return typeof text === 'string' && text.length <= MAX_INTERACTION_TEXT_CHARS;
}

export function isRowUpdate(value: unknown): value is RowUpdate {
  return (
    !!value &&
    typeof value === 'object' &&
    'row' in value &&
    validRow(value.row) &&
    (!('inputs' in value) || validInputs(value.inputs)) &&
    (!('text' in value) || validText(value.text)) &&
    (!('ticking' in value) || typeof value.ticking === 'boolean') &&
    'hidden' in value &&
    typeof value.hidden === 'boolean'
  );
}
