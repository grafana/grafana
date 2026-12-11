import { type InputValue, validText } from './afterRender';

interface TextInputEvent {
  readonly type: 'input';
  readonly target: TextInput;
  readonly currentTarget: TextInput;
}

type Listener = (this: TextInput, event: TextInputEvent) => void;

export interface TextInput {
  value: string;
  addEventListener(type: 'input', listener: Listener): void;
  removeEventListener(type: 'input', listener: Listener): void;
}

export function createInputBindings(values: InputValue[]) {
  const writes = new Map<string, string>();
  const bindings = new Map(
    values.map(({ name, value }) => {
      const listeners = new Set<Listener>();
      const input: TextInput = Object.freeze({
        get value() {
          return value;
        },
        set value(next: string) {
          if (!validText(next)) {
            throw new Error('Invalid input value');
          }
          value = next;
          writes.set(name, next);
        },
        addEventListener(type: 'input', listener: Listener) {
          if (type !== 'input' || typeof listener !== 'function') {
            throw new Error('Unsupported input listener');
          }
          listeners.add(listener);
        },
        removeEventListener(type: 'input', listener: Listener) {
          if (type === 'input') {
            listeners.delete(listener);
          }
        },
      });
      return [
        name,
        {
          input,
          dispatch(next: string) {
            value = next;
            const event = Object.freeze({ type: 'input' as const, target: input, currentTarget: input });
            for (const listener of Array.from(listeners)) {
              if (listeners.has(listener)) {
                listener.call(input, event);
              }
            }
          },
        },
      ] as const;
    })
  );
  return {
    querySelector(selector: string) {
      const name = /^input\[data-input="([\w-]+)"\]$/.exec(selector)?.[1];
      return name ? (bindings.get(name)?.input ?? null) : null;
    },
    dispatch({ name, value }: InputValue) {
      bindings.get(name)?.dispatch(value);
    },
    takeWrites() {
      const inputs = Array.from(writes, ([name, value]) => ({ name, value }));
      writes.clear();
      return inputs.length ? { inputs } : {};
    },
  };
}
