import { createTextInteractions } from './guestDisclosure';

it('keeps callback identity and hidden state scoped to each mount and row', () => {
  const shim = createTextInteractions(({ element }) => {
    const button = element.querySelector('button[data-action="show"]')!;
    const details = element.querySelector('#details')!;
    expect(element.querySelector('body')).toBeNull();
    expect(element.querySelector('[data-ref="details"]')).toBe(details);
    const removed = jest.fn();
    button.addEventListener('click', removed);
    button.removeEventListener('click', removed);
    const toggle = function (this: typeof button, event: { currentTarget: typeof button }) {
      expect(event.currentTarget).toBe(this);
      expect(removed).not.toHaveBeenCalled();
      details.hidden = !details.hidden;
    };
    button.addEventListener('click', toggle);
    button.addEventListener('click', toggle);
  });
  const rows = Array(2).fill({ action: 'show', ref: 'details', hidden: true });
  const mount = () => shim.dispatch({ type: 'mount', rows, invalid: false });
  expect(mount()).toEqual([
    { row: 0, hidden: true },
    { row: 1, hidden: true },
  ]);
  expect(shim.dispatch({ type: 'click', row: 1 })).toEqual([{ row: 1, hidden: false }]);
  expect(shim.dispatch({ type: 'click', row: 0 })).toEqual([{ row: 0, hidden: false }]);
  shim.release();
  expect(shim.dispatch({ type: 'click', row: 1 })).toEqual([]);
  expect(mount()[1].hidden).toBe(true);
});

it('runs a row-local tick callback until the script unsubscribes', () => {
  const shim = createTextInteractions(({ element, onTick }) => {
    const clock = element.querySelector('[data-ref="clock"]')!;
    const stop = onTick(() => {
      clock.textContent = 'Finished';
      stop();
    });
    clock.textContent = 'Counting';
  });
  expect(shim.dispatch({ type: 'mount', rows: [{ ref: 'clock', text: '', hidden: false }], invalid: false })).toEqual([
    { row: 0, hidden: false, text: 'Counting', ticking: true },
  ]);
  expect(shim.dispatch({ type: 'tick' })).toEqual([{ row: 0, hidden: false, text: 'Finished' }]);
  expect(shim.dispatch({ type: 'tick' })).toEqual([]);
});
