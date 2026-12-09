import { act, renderHook } from '@testing-library/react';

import { useFillAvailableHeight } from './useFillAvailableHeight';

const observerCallbacks: ResizeObserverCallback[] = [];
const originalResizeObserver = global.ResizeObserver;

beforeAll(() => {
  global.ResizeObserver = class {
    constructor(callback: ResizeObserverCallback) {
      observerCallbacks.push(callback);
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

afterAll(() => {
  global.ResizeObserver = originalResizeObserver;
});

afterEach(() => {
  observerCallbacks.length = 0;
  document.body.innerHTML = '';
});

function setRect(element: HTMLElement, top: number, bottom: number) {
  jest.spyOn(element, 'getBoundingClientRect').mockReturnValue({ top, bottom } as DOMRect);
}

// 800px scroller; wrapper 300px down; 50px content + 16px margin below it.
function setupLayout() {
  const scrollElement = document.createElement('div');
  const content = document.createElement('div');
  const element = document.createElement('div');
  content.appendChild(element);
  scrollElement.appendChild(content);
  document.body.appendChild(scrollElement);

  Object.defineProperty(scrollElement, 'clientHeight', { value: 800 });
  content.style.marginBottom = '16px';
  setRect(scrollElement, 100, 900);
  setRect(content, 100, 450);
  setRect(element, 400, 400);

  return { scrollElement, content, element };
}

function triggerResize() {
  act(() => {
    for (const callback of observerCallbacks) {
      callback([], {} as ResizeObserver);
    }
  });
}

describe('useFillAvailableHeight', () => {
  it('returns the height that fits the content in the scroll container', () => {
    const { scrollElement, element } = setupLayout();

    const { result } = renderHook(() => useFillAvailableHeight(scrollElement, element));

    // 800 visible - 300 above the wrapper - (50 content + 16 margin) below it
    expect(result.current).toBe(434);
  });

  it('returns the same height when the container is scrolled', () => {
    const { scrollElement, content, element } = setupLayout();
    Object.defineProperty(scrollElement, 'scrollTop', { value: 200 });
    setRect(content, -100, 250);
    setRect(element, 200, 200);

    const { result } = renderHook(() => useFillAvailableHeight(scrollElement, element));

    expect(result.current).toBe(434);
  });

  it('recalculates when content above the element grows', () => {
    const { scrollElement, content, element } = setupLayout();
    const { result } = renderHook(() => useFillAvailableHeight(scrollElement, element));

    setRect(content, 100, 550);
    setRect(element, 500, 500);
    triggerResize();

    expect(result.current).toBe(334);
  });

  it('keeps the same height once the element has grown to it', () => {
    const { scrollElement, content, element } = setupLayout();
    const { result } = renderHook(() => useFillAvailableHeight(scrollElement, element));

    setRect(element, 400, 834);
    setRect(content, 100, 884);
    triggerResize();

    expect(result.current).toBe(434);
  });

  it('returns 0 when the element starts below the visible area', () => {
    const { scrollElement, content, element } = setupLayout();
    setRect(content, 100, 1050);
    setRect(element, 1000, 1000);

    const { result } = renderHook(() => useFillAvailableHeight(scrollElement, element));

    expect(result.current).toBe(0);
  });

  it('returns undefined until the scroll container is available', () => {
    const { element } = setupLayout();

    const { result } = renderHook(() => useFillAvailableHeight(undefined, element));

    expect(result.current).toBeUndefined();
  });
});
