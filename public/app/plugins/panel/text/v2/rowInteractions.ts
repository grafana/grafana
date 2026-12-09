import { type InteractionEvent, isRowUpdate, type RowInteractions } from './afterRender';

/** A binding belongs to one render pass. A live VM can already be serving a newer page. */
export function createRowInteractions(
  html: string[],
  isCurrent: () => boolean,
  evaluate: (command: { interaction: InteractionEvent } | { release: true }) => string,
  warn: (reason: 'markup' | 'script') => void,
  inputScope?: string
): RowInteractions {
  let names: Array<Set<string>> = [];
  let mounted = false;
  const ticking = new Set<number>();
  return {
    html,
    inputScope,
    release() {
      if (isCurrent() && mounted) {
        mounted = false;
        try {
          evaluate({ release: true });
        } catch {
          // An interrupted VM may already be unusable.
        }
      }
    },
    dispatch(event) {
      if (!isCurrent()) {
        return [];
      }
      if (event.type === 'mount') {
        mounted = false;
        ticking.clear();
        if (event.rows.length !== html.length) {
          return [];
        }
        names = event.rows.map((row) => new Set(row?.inputs?.map((input) => input.name)));
      } else if (
        !mounted ||
        (event.type === 'tick' ? !ticking.size : event.row >= html.length) ||
        (event.type === 'input' && !names[event.row]?.has(event.name))
      ) {
        return [];
      }
      try {
        const updates: unknown = JSON.parse(evaluate({ interaction: event }));
        const expectedRows =
          event.type === 'click' || event.type === 'input'
            ? [event.row]
            : event.type === 'tick'
              ? Array.from(ticking).sort((a, b) => a - b)
              : html.keys();
        const rows = Array.from(expectedRows);
        if (!Array.isArray(updates) || updates.length !== rows.length) {
          throw new Error('Unexpected interaction response');
        }
        const states = updates.map((value: unknown, index: number) => {
          if (
            !isRowUpdate(value) ||
            value.row !== rows[index] ||
            value.inputs?.some((input) => !names[value.row]?.has(input.name))
          ) {
            throw new Error('Invalid disclosure state');
          }
          return {
            row: value.row,
            hidden: value.hidden,
            ...(value.inputs ? { inputs: value.inputs.map(({ name, value }) => ({ name, value })) } : {}),
            ...(value.text === undefined ? {} : { text: value.text }),
            ...(value.ticking ? { ticking: true } : {}),
          };
        });
        for (const state of states) {
          if (state.ticking) {
            ticking.add(state.row);
          } else {
            ticking.delete(state.row);
          }
        }
        mounted = true;
        if (event.type === 'mount' && event.invalid) {
          warn('markup');
        }
        return states;
      } catch {
        mounted = false;
        warn('script');
        return [];
      }
    },
  };
}
