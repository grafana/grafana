import { act, renderHook, waitFor } from '@testing-library/react';

import { useAnchoredMenu } from './useAnchoredMenu';

it('keeps the last position and dismisses once when the anchor container is removed without scrolling', async () => {
  const container = document.createElement('div');
  const cell = document.createElement('div');
  container.appendChild(cell);
  document.body.appendChild(container);
  const initialRect = {
    x: 100,
    y: 200,
    left: 100,
    top: 200,
    right: 150,
    bottom: 220,
    width: 50,
    height: 20,
    toJSON: () => ({}),
  };
  const rect = jest.spyOn(cell, 'getBoundingClientRect').mockReturnValue(initialRect);
  const anchor = { clientX: 125, clientY: 210, contextElement: cell };
  const onClose = jest.fn();
  const { result, unmount } = renderHook(() => useAnchoredMenu(anchor, onClose));

  rect.mockReturnValue({ ...initialRect, top: 180 });
  expect(result.current.reference?.getBoundingClientRect()).toMatchObject({ x: 125, y: 190 });
  act(() => {
    container.remove();
    rect.mockReturnValue({ ...initialRect, left: 0, top: 0 });
    expect(result.current.reference?.getBoundingClientRect()).toMatchObject({ x: 125, y: 190 });
  });
  await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
  act(() => window.dispatchEvent(new Event('scroll')));
  expect(onClose).toHaveBeenCalledTimes(1);
  unmount();
});

it.each([true, false])(
  'dismisses after an element resize moves the anchor beyond 80px (tracking=%s)',
  (trackPosition) => {
    let notifyResize = () => {};
    const disconnect = jest.fn();
    const resizeObserver = jest.spyOn(global, 'ResizeObserver').mockImplementation((callback) => {
      const observer: ResizeObserver = { observe: jest.fn(), unobserve: jest.fn(), disconnect };
      notifyResize = () => callback([], observer);
      return observer;
    });
    const cell = document.createElement('div');
    document.body.appendChild(cell);
    const initial = {
      x: 100,
      y: 200,
      left: 100,
      top: 200,
      right: 150,
      bottom: 220,
      width: 50,
      height: 20,
      toJSON: () => ({}),
    };
    const rect = jest.spyOn(cell, 'getBoundingClientRect').mockReturnValue(initial);
    const anchor = { clientX: 125, clientY: 210, contextElement: cell };
    const onClose = jest.fn();
    const { result, unmount } = renderHook(() => useAnchoredMenu(anchor, onClose, trackPosition));
    try {
      rect.mockReturnValue({ ...initial, left: 20, width: 40 });
      act(() => notifyResize());
      expect(result.current.reference?.getBoundingClientRect()).toMatchObject({ x: 45, y: 210 });
      expect(onClose).not.toHaveBeenCalled();
      rect.mockReturnValue({ ...initial, left: 19, width: 30 });
      act(() => notifyResize());
      expect(onClose).toHaveBeenCalledTimes(1);
      act(() => notifyResize());
      expect(onClose).toHaveBeenCalledTimes(1);
    } finally {
      unmount();
      cell.remove();
      resizeObserver.mockRestore();
    }
    expect(disconnect).toHaveBeenCalledTimes(1);
  }
);

it('dismisses on a layout shift without scrolling or resizing', () => {
  let notifyMove = () => {};
  const intersectionObserver = jest.spyOn(global, 'IntersectionObserver').mockImplementation((callback) => {
    const observer: IntersectionObserver = {
      root: null,
      rootMargin: '',
      thresholds: [1],
      observe: jest.fn(),
      unobserve: jest.fn(),
      disconnect: jest.fn(),
      takeRecords: () => [],
    };
    notifyMove = () =>
      callback(
        [
          {
            target: cell,
            boundingClientRect: cell.getBoundingClientRect(),
            intersectionRatio: 0.5,
            intersectionRect: cell.getBoundingClientRect(),
            isIntersecting: false,
            rootBounds: null,
            time: 0,
          },
        ],
        observer
      );
    return observer;
  });
  const cell = document.createElement('div');
  document.body.appendChild(cell);
  const initial = {
    x: 100,
    y: 200,
    left: 100,
    top: 200,
    right: 150,
    bottom: 220,
    width: 50,
    height: 20,
    toJSON: () => ({}),
  };
  const rect = jest.spyOn(cell, 'getBoundingClientRect').mockReturnValue(initial);
  const anchor = { clientX: 125, clientY: 210, contextElement: cell };
  const onClose = jest.fn();
  const { result, unmount } = renderHook(() => useAnchoredMenu(anchor, onClose));
  try {
    expect(result.current.position).toMatchObject({ x: 125, y: 210 });
    rect.mockReturnValue({ ...initial, top: 119 });
    act(() => notifyMove());
    expect(onClose).toHaveBeenCalledTimes(1);
  } finally {
    unmount();
    cell.remove();
    intersectionObserver.mockRestore();
  }
});
