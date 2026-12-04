import { fireEvent, render, screen } from 'test/test-utils';

import { MegaMenuResizeHandle } from './MegaMenuResizeHandle';
import { MENU_WIDTH_VARIABLE } from './menuWidth';

const setup = (width = 320) => {
  const onWidthChange = jest.fn();
  const { user } = render(<MegaMenuResizeHandle width={width} controls="menu-nav" onWidthChange={onWidthChange} />);
  return { onWidthChange, user, handle: screen.getByRole('separator', { name: 'Resize menu' }) };
};

describe('MegaMenuResizeHandle', () => {
  const originalPointerEvent = window.PointerEvent;

  beforeAll(() => {
    // jsdom has no PointerEvent, so fireEvent would drop the pointer id and coordinates.
    class PointerEventMock extends MouseEvent {
      pointerId: number;
      constructor(type: string, init: PointerEventInit = {}) {
        super(type, init);
        this.pointerId = init.pointerId ?? 0;
      }
    }
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    window.PointerEvent = PointerEventMock as unknown as typeof PointerEvent;
  });

  afterAll(() => {
    window.PointerEvent = originalPointerEvent;
  });

  beforeEach(() => {
    window.innerWidth = 1600;
  });

  afterEach(() => {
    document.documentElement.style.removeProperty(MENU_WIDTH_VARIABLE);
  });

  it('describes the width and its limits', () => {
    const { handle } = setup(320);

    expect(handle).toHaveAttribute('aria-valuenow', '320');
    expect(handle).toHaveAttribute('aria-valuemin', '240');
    expect(handle).toHaveAttribute('aria-valuemax', '560');
  });

  it('tells assistive technology its value and its keys', () => {
    const { handle } = setup(320);

    expect(handle).toHaveAttribute('aria-controls', 'menu-nav');
    expect(handle).toHaveAttribute('aria-valuetext', '320 pixels wide');
    expect(handle).toHaveAttribute('aria-keyshortcuts', expect.stringContaining('Home'));
    expect(handle).toHaveAccessibleDescription(/arrow keys to resize.*Shift.*Home to reset/);
  });

  it('announces the most the window allows', () => {
    window.innerWidth = 1000;
    const { handle } = setup(320);

    expect(handle).toHaveAttribute('aria-valuemax', '400');
  });

  it('steps the width with the arrow keys, and further with Shift', async () => {
    const { handle, onWidthChange, user } = setup(320);
    handle.focus();

    await user.keyboard('{ArrowRight}');
    expect(onWidthChange).toHaveBeenLastCalledWith(336);

    await user.keyboard('{ArrowLeft}');
    expect(onWidthChange).toHaveBeenLastCalledWith(304);

    await user.keyboard('{Shift>}{ArrowRight}{/Shift}');
    expect(onWidthChange).toHaveBeenLastCalledWith(384);
  });

  it('keeps the width within its limits', async () => {
    const { handle, onWidthChange, user } = setup(240);
    handle.focus();

    await user.keyboard('{ArrowLeft}');

    expect(onWidthChange).toHaveBeenLastCalledWith(240);
  });

  it('goes back to the default with Home or a double-click', async () => {
    const { handle, onWidthChange, user } = setup(400);
    handle.focus();

    await user.keyboard('{Home}');
    expect(onWidthChange).toHaveBeenLastCalledWith(320);

    onWidthChange.mockClear();
    await user.dblClick(handle);
    expect(onWidthChange).toHaveBeenCalledWith(320);
  });

  it('shows the width while dragging, and saves it on release', () => {
    const { handle, onWidthChange } = setup(320);

    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, clientX: 320 });
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 420 });

    expect(document.documentElement.style.getPropertyValue(MENU_WIDTH_VARIABLE)).toBe('clamp(240px, 420px, 40vw)');
    expect(onWidthChange).not.toHaveBeenCalled();

    fireEvent.pointerUp(handle, { pointerId: 1, clientX: 420 });

    expect(onWidthChange).toHaveBeenCalledTimes(1);
    expect(onWidthChange).toHaveBeenCalledWith(420);
  });

  it('stops a drag at the maximum width', () => {
    const { handle, onWidthChange } = setup(320);

    fireEvent.pointerDown(handle, { pointerId: 1, button: 0, clientX: 320 });
    fireEvent.pointerMove(handle, { pointerId: 1, clientX: 1200 });
    fireEvent.pointerUp(handle, { pointerId: 1, clientX: 1200 });

    expect(onWidthChange).toHaveBeenCalledWith(560);
  });
});
