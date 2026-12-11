import { MAX_INTERACTION_TEXT_CHARS, MAX_ROW_INPUTS, type InputValue, validName, validText } from './afterRender';

export function prepareInputs(
  root: HTMLElement,
  notify: (value: InputValue) => void,
  previous?: Map<string, InputState>
) {
  const markers = Array.from(root.querySelectorAll<HTMLElement>('span[data-input]'));
  if (markers.length > MAX_ROW_INPUTS) {
    throw new Error('Too many inputs');
  }
  const controls = new Map<string, HTMLInputElement>();
  for (const marker of markers) {
    const name = marker.dataset.input;
    const label = marker.textContent.trim();
    if (!validName(name) || controls.has(name) || marker.children.length || !label || !validText(label)) {
      throw new Error('Expected uniquely named inputs with visible labels');
    }
    const input = document.createElement('input');
    input.type = 'text';
    input.autocomplete = 'off';
    input.maxLength = MAX_INTERACTION_TEXT_CHARS;
    input.dataset.input = name;
    controls.set(name, input);
  }
  for (const marker of markers) {
    const name = marker.dataset.input!;
    const input = controls.get(name)!;
    const label = document.createElement('label');
    label.textContent = marker.textContent;
    label.append(input);
    marker.replaceWith(label);
    const saved = previous?.get(name);
    if (saved) {
      input.value = saved.value;
      if (saved.selection && document.activeElement === document.body) {
        input.focus({ preventScroll: true });
        input.setSelectionRange(...saved.selection);
      }
    }
    input.addEventListener('input', () => notify({ name, value: input.value }));
  }
  return controls;
}

interface InputState {
  value: string;
  selection?: [number | null, number | null];
}

export function captureInputs(controls?: Map<string, HTMLInputElement>) {
  return new Map(
    Array.from(controls ?? [], ([name, input]): [string, InputState] => [
      name,
      {
        value: input.value,
        selection: document.activeElement === input ? [input.selectionStart, input.selectionEnd] : undefined,
      },
    ])
  );
}
