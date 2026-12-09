import { type DisclosureSnapshot, validName, validText } from './afterRender';
import { randomId } from './sandboxProtocol';

/** Resolve only already-sanitized, row-local nodes. Never evaluate a guest-supplied selector in the iframe. */
export function prepareDisclosure(root: HTMLElement, click: () => void) {
  const controls = root.querySelectorAll('[data-action]');
  if (!controls.length) {
    const refs = root.querySelectorAll<HTMLElement>('div[data-ref], section[data-ref]');
    if (!refs.length) {
      return;
    }
    const target = refs[0];
    const ref = target.dataset.ref;
    if (refs.length !== 1 || !validName(ref) || target.children.length || !validText(target.textContent)) {
      throw new Error('Invalid text target');
    }
    const snapshot: DisclosureSnapshot = { ref, hidden: Boolean(target.hidden), text: target.textContent };
    return {
      snapshot,
      update(hidden: boolean, text?: string) {
        target.hidden = hidden;
        if (text !== undefined && text !== target.textContent) {
          target.textContent = text;
        }
      },
    };
  }
  const button = controls[0];
  const ref = button.getAttribute('aria-controls');
  const action = button.getAttribute('data-action');
  const targets = Array.from(root.querySelectorAll<HTMLElement>('[data-ref]')).filter((el) => el.dataset.ref === ref);
  if (
    controls.length !== 1 ||
    !(button instanceof HTMLButtonElement) ||
    !button.textContent?.trim() ||
    !validName(action) ||
    !validName(ref) ||
    targets.length !== 1 ||
    targets[0].contains(button)
  ) {
    throw new Error('Invalid disclosure');
  }
  const details = targets[0];
  button.type = 'button';
  details.id = 'text-details-' + randomId();
  button.setAttribute('aria-controls', details.id);
  const update = (hidden: boolean) => {
    if (hidden && details.contains(document.activeElement)) {
      button.focus();
    }
    details.hidden = hidden;
    button.setAttribute('aria-expanded', String(!hidden));
  };
  update(Boolean(details.hidden));
  button.addEventListener('click', click);
  const snapshot: DisclosureSnapshot = { action, ref, hidden: Boolean(details.hidden) };
  return { snapshot, update };
}
