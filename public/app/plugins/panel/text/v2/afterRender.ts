/** One native disclosure per rendered row. Node names are authored, row indexes are assigned by the runtime. */
export interface DisclosureSnapshot {
  action?: string;
  text?: string;
  ref: string;
  hidden: boolean;
}

export type InteractionEvent =
  | { type: 'mount'; rows: Array<DisclosureSnapshot | null>; invalid: boolean }
  | { type: 'click'; row: number }
  | { type: 'tick' };

export interface RowUpdate {
  text?: string;
  ticking?: boolean;
  row: number;
  hidden: boolean;
}

export interface RowInteractions {
  html: string[];
  release(): void;
  dispatch(event: InteractionEvent): RowUpdate[];
}

export function validName(value: unknown): value is string {
  return typeof value === 'string' && /^[A-Za-z][\w-]{0,63}$/.test(value);
}

export function validRow(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 && value < 1000;
}

export function isInteractionEvent(event: unknown): event is InteractionEvent {
  if (!event || typeof event !== 'object' || !('type' in event)) {
    return false;
  }
  if (event.type === 'tick') {
    return true;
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
    event.rows.length <= 1000 &&
    event.rows.every(
      (row) =>
        row === null ||
        (row &&
          (row.action === undefined || validName(row.action)) &&
          (row.text === undefined || validText(row.text)) &&
          validName(row.ref) &&
          typeof row.hidden === 'boolean')
    )
  );
}

export function validText(text: unknown): text is string {
  return typeof text === 'string' && text.length <= 512;
}

export function isRowUpdate(value: unknown): value is RowUpdate {
  return (
    !!value &&
    typeof value === 'object' &&
    'row' in value &&
    validRow(value.row) &&
    (!('text' in value) || validText(value.text)) &&
    (!('ticking' in value) || typeof value.ticking === 'boolean') &&
    'hidden' in value &&
    typeof value.hidden === 'boolean'
  );
}
