import type { DisclosureSnapshot, InputValue, InteractionEvent, RowUpdate } from './afterRender';
import { createInputBindings, type TextInput } from './guestInputs';

export interface DisclosureEvent extends Pick<MouseEvent, 'type'> {
  readonly type: 'click';
  readonly target: DisclosureButton;
  readonly currentTarget: DisclosureButton;
}

type ClickListener = (this: DisclosureButton, event: DisclosureEvent) => void;

export interface DisclosureButton {
  addEventListener(type: 'click', listener: ClickListener): void;
  removeEventListener(type: 'click', listener: ClickListener): void;
}

export interface DisclosureTarget {
  hidden: boolean;
  textContent?: string;
}

export interface AfterRenderElement {
  querySelector(selector: `button[data-action="${string}"]`): DisclosureButton | null;
  querySelector(selector: `[data-ref="${string}"]` | `#${string}`): DisclosureTarget | null;
  querySelector(selector: `input[data-input="${string}"]`): TextInput | null;
  querySelector(selector: string): DisclosureTarget | DisclosureButton | TextInput | null;
}

interface AfterRenderContext {
  element: AfterRenderElement;
  onTick(callback: () => void): () => void;
}

// This module is bundled as guest source. Its closures and the author's listeners live only in QuickJS.
export function createTextInteractions(run: (context: AfterRenderContext) => void) {
  const contexts: object[] = [];
  const ticks = new Map<number, () => RowUpdate>();
  const inputs = new Map<number, (value: InputValue) => RowUpdate>();
  const clicks = new Map<number, () => RowUpdate>();

  function mount(row: number, snapshot: DisclosureSnapshot | null) {
    const bindings = createInputBindings(snapshot?.inputs ?? []);
    const listeners = new Set<ClickListener>();
    const button: DisclosureButton = Object.freeze({
      addEventListener(type: 'click', listener: ClickListener) {
        if (type !== 'click' || typeof listener !== 'function') {
          throw new Error('Unsupported listener');
        }
        listeners.add(listener);
      },
      removeEventListener(type: 'click', listener: ClickListener) {
        if (type === 'click') {
          listeners.delete(listener);
        }
      },
    });
    const details: DisclosureTarget = {
      hidden: snapshot?.hidden ?? false,
      ...(snapshot?.text === undefined ? {} : { textContent: snapshot.text }),
    };
    function querySelector(selector: `button[data-action="${string}"]`): DisclosureButton | null;
    function querySelector(selector: `[data-ref="${string}"]` | `#${string}`): DisclosureTarget | null;
    function querySelector(selector: `input[data-input="${string}"]`): TextInput | null;
    function querySelector(selector: string): DisclosureButton | DisclosureTarget | TextInput | null;
    function querySelector(selector: string): DisclosureButton | DisclosureTarget | TextInput | null {
      if (!snapshot) {
        return null;
      }
      if (snapshot.action && selector === `button[data-action="${snapshot.action}"]`) {
        return button;
      }
      if (snapshot.ref && (selector === `[data-ref="${snapshot.ref}"]` || selector === '#' + snapshot.ref)) {
        return details;
      }
      return bindings.querySelector(selector);
    }
    const state = () => ({
      row,
      ...bindings.takeWrites(),
      hidden: Boolean(details.hidden),
      ...(snapshot?.text !== undefined ? { text: details.textContent } : {}),
      ...(ticks.has(row) ? { ticking: true } : {}),
    });
    run({
      ...contexts[row],
      element: Object.freeze({ querySelector }),
      onTick(callback) {
        if (typeof callback !== 'function' || ticks.has(row)) {
          throw Error('Expected one tick callback per row');
        }
        const tick = () => {
          callback();
          return state();
        };
        ticks.set(row, tick);
        return () => {
          if (ticks.get(row) === tick) {
            ticks.delete(row);
          }
        };
      },
    });
    if (snapshot?.inputs?.length) {
      inputs.set(row, (value) => {
        bindings.dispatch(value);
        return state();
      });
    }
    if (snapshot?.action) {
      clicks.set(row, () => {
        const click: DisclosureEvent = Object.freeze({ type: 'click', target: button, currentTarget: button });
        for (const listener of Array.from(listeners)) {
          if (listeners.has(listener)) {
            listener.call(button, click);
          }
        }
        return state();
      });
    }
    return state();
  }

  return {
    remember(row: number, context: object) {
      if (row === 0) {
        contexts.length = 0;
        inputs.clear();
        clicks.clear();
        ticks.clear();
      }
      contexts[row] = context;
    },
    release() {
      inputs.clear();
      clicks.clear();
      ticks.clear();
    },
    dispatch(event: InteractionEvent): RowUpdate[] {
      if (event.type === 'mount') {
        inputs.clear();
        clicks.clear();
        ticks.clear();
        return event.rows.map((snapshot, index) => mount(index, snapshot));
      }
      if (event.type === 'tick') {
        return Array.from(ticks)
          .sort(([a], [b]) => a - b)
          .map(([, tick]) => tick());
      }
      if (event.type === 'input') {
        const input = inputs.get(event.row);
        return input ? [input(event)] : [];
      }
      const click = clicks.get(event.row);
      return click ? [click()] : [];
    },
  };
}
