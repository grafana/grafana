import { pinScrollIntoView, SCROLL_PIN_MAX_MS, SCROLL_PIN_SETTLE_MS } from './pinScrollIntoView';

class MockResizeObserver implements ResizeObserver {
  static instances: MockResizeObserver[] = [];

  observedTargets: Element[] = [];
  disconnect = jest.fn();

  constructor(public callback: ResizeObserverCallback) {
    MockResizeObserver.instances.push(this);
  }

  observe(target: Element) {
    this.observedTargets.push(target);
  }

  unobserve() {}
}

describe('pinScrollIntoView', () => {
  let scrollIntoViewSpy: jest.Mock;
  let originalScrollIntoView: typeof HTMLElement.prototype.scrollIntoView;
  let originalResizeObserver: typeof ResizeObserver;

  let boundary: HTMLDivElement;
  let container: HTMLDivElement;
  let cleanup: () => void;

  beforeEach(() => {
    jest.useFakeTimers();
    // jsdom doesn't implement scrollIntoView, so patch the prototype rather than spy on it.
    originalScrollIntoView = HTMLElement.prototype.scrollIntoView;
    scrollIntoViewSpy = jest.fn();
    HTMLElement.prototype.scrollIntoView = scrollIntoViewSpy;

    originalResizeObserver = global.ResizeObserver;
    MockResizeObserver.instances = [];
    global.ResizeObserver = MockResizeObserver as unknown as typeof ResizeObserver;
  });

  afterEach(() => {
    cleanup();
    boundary.remove();
    jest.useRealTimers();
    HTMLElement.prototype.scrollIntoView = originalScrollIntoView;
    global.ResizeObserver = originalResizeObserver;
  });

  function setup(scope: 'tab' | 'reflow' | 'overflow' | 'document' = 'tab') {
    const parent = document.createElement('div');
    const element = document.createElement('div');
    parent.appendChild(element);
    container = document.createElement('div');
    container.tabIndex = 0;
    boundary = document.createElement('div');
    if (scope === 'tab') {
      boundary.dataset.panelTabScrollBoundary = '';
    } else if (scope === 'overflow' || scope === 'reflow') {
      Object.defineProperty(container, 'scrollHeight', { value: 300, configurable: true });
    }
    container.style.overflowY = 'auto';
    parent.style.overflowY = 'auto';
    if (scope === 'reflow') {
      const tab = document.createElement('div');
      tab.dataset.panelTabScrollBoundary = '';
      tab.appendChild(parent);
      container.appendChild(tab);
    } else {
      container.appendChild(parent);
    }
    boundary.appendChild(container);
    document.body.appendChild(boundary);

    const onDone = jest.fn();
    const cancel = pinScrollIntoView(element, onDone);
    cleanup = cancel;
    const observer = MockResizeObserver.instances[0];

    return {
      element,
      parent,
      onDone,
      cancel,
      observer,
      // Simulates a ResizeObserver callback reporting the observed target at `height`. jsdom's
      // getBoundingClientRect returns 0, so the baseline height measured at pin start is 0.
      fireResize: (height: number) => observer.callback([{ contentRect: { height } } as ResizeObserverEntry], observer),
    };
  }

  it('scrolls the element into view immediately, animating the deliberate navigation', () => {
    const { element, parent, observer } = setup();

    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(1);
    expect(scrollIntoViewSpy.mock.instances[0]).toBe(element);
    expect(scrollIntoViewSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' });
    // Observes the parent: siblings growing change the parent's size, not the element's.
    expect(observer.observedTargets).toEqual([parent]);
  });

  it('ignores observations where the height has not changed, so the animation is not cut short by no-op re-pins', () => {
    const { fireResize } = setup();

    // ResizeObserver's initial observation right after observe(), with nothing grown yet.
    fireResize(0);

    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(1);
  });

  it('re-pins on the initial observation when content already grew in the same frame (cached editors on a re-add)', () => {
    const { element, fireResize } = setup();

    fireResize(300);

    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(2);
    expect(scrollIntoViewSpy.mock.instances[1]).toBe(element);
    // Smooth, so the correction re-targets the in-flight animation instead of jump-cutting.
    expect(scrollIntoViewSpy).toHaveBeenLastCalledWith({ behavior: 'smooth', block: 'start' });
  });

  it('re-pins as the surrounding content keeps growing', () => {
    const { element, fireResize } = setup();

    fireResize(100);
    fireResize(200);

    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(3);
    expect(scrollIntoViewSpy.mock.instances[2]).toBe(element);
    expect(scrollIntoViewSpy).toHaveBeenLastCalledWith({ behavior: 'smooth', block: 'start' });
  });

  it('does not re-pin when consecutive observations report the same height', () => {
    const { fireResize } = setup();

    fireResize(100);
    fireResize(100);

    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(2);
  });

  it('reports done once the layout stays quiet for the settle window', () => {
    const { onDone, observer } = setup();

    jest.advanceTimersByTime(SCROLL_PIN_SETTLE_MS - 1);
    expect(onDone).not.toHaveBeenCalled();

    jest.advanceTimersByTime(1);
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
    expect(jest.getTimerCount()).toBe(0);
  });

  it('restarts the settle window on every height change', () => {
    const { onDone, fireResize } = setup();

    fireResize(100);
    jest.advanceTimersByTime(SCROLL_PIN_SETTLE_MS - 1);
    fireResize(200);
    jest.advanceTimersByTime(SCROLL_PIN_SETTLE_MS - 1);
    expect(onDone).not.toHaveBeenCalled();

    jest.advanceTimersByTime(1);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('finishes at the original deadline even if the layout never settles', () => {
    const { fireResize, onDone, observer, cancel } = setup();

    for (let elapsed = 1000; elapsed < SCROLL_PIN_MAX_MS; elapsed += 1000) {
      jest.advanceTimersByTime(1000);
      fireResize(elapsed);
    }
    jest.advanceTimersByTime(999);
    expect(onDone).not.toHaveBeenCalled();
    jest.advanceTimersByTime(1);

    cancel();
    fireResize(6000);
    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(5);
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
    expect(jest.getTimerCount()).toBe(0);
  });

  it.each(['wheel', 'touchmove', 'pointerdown', 'mousedown'])('yields once on %s', (type) => {
    const { element, onDone, observer, fireResize, cancel } = setup();
    const remove = jest.spyOn(container, 'removeEventListener');

    const target = type === 'mousedown' ? container : element;
    if (type === 'pointerdown') {
      target.addEventListener(type, (event) => event.stopPropagation());
    }
    target.dispatchEvent(new Event(type, { bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(jest.getTimerCount()).toBe(0);

    container.dispatchEvent(new Event('wheel'));
    fireResize(100);
    cancel();
    jest.advanceTimersByTime(SCROLL_PIN_MAX_MS);
    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(1);
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
    expect(remove.mock.calls.map(([name]) => name).sort()).toEqual([
      'keydown',
      'mousedown',
      'pointerdown',
      'touchmove',
      'wheel',
    ]);
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it.each(['PageDown', 'ArrowDown', ' '])('only yields to %p on the scroll container', (key) => {
    const { element, onDone, fireResize } = setup();
    const editor = document.createElement('textarea');
    element.appendChild(editor);
    editor.focus();
    jest.advanceTimersByTime(0);
    editor.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
    container.dispatchEvent(new Event('scroll'));
    document.body.dispatchEvent(new Event('wheel', { bubbles: true }));
    fireResize(100);
    expect(document.activeElement).toBe(editor);
    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(2);
    expect(onDone).not.toHaveBeenCalled();

    container.focus();
    expect(document.activeElement).toBe(container);
    container.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }));
    expect(onDone).not.toHaveBeenCalled();
    container.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
    expect(jest.getTimerCount()).toBe(0);
  });

  it('yields to a splitter outside the tab', () => {
    const { onDone } = setup();
    const splitter = document.createElement('div');
    splitter.setAttribute('role', 'separator');
    boundary.appendChild(splitter);
    splitter.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it.each(['wheel', 'touchmove'])('ignores independent pane %s and rechecks outer overflow', (type) => {
    const { onDone } = setup('reflow');
    const pane = document.createElement('div');
    const child = document.createElement('div');
    pane.appendChild(child);
    container.appendChild(pane);
    pane.style.overflowY = 'auto';
    Object.defineProperty(pane, 'scrollHeight', { value: 200 });
    child.dispatchEvent(new Event(type, { bubbles: true }));
    expect(onDone).not.toHaveBeenCalled();
    Object.defineProperty(container, 'scrollHeight', { value: 0 });
    container.dispatchEvent(new Event(type, { bubbles: true }));
    expect(onDone).not.toHaveBeenCalled();
    Object.defineProperty(container, 'scrollHeight', { value: 300 });
    container.dispatchEvent(new Event(type, { bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('yields when a shared ancestor starts overflowing after pinning', () => {
    const { onDone } = setup();
    const page = document.createElement('div');
    page.style.overflowY = 'auto';
    document.body.appendChild(page);
    page.appendChild(boundary);
    Object.defineProperty(page, 'scrollHeight', { value: 300 });
    page.dispatchEvent(new Event('wheel', { bubbles: true }));
    page.remove();
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it.each(['keydown', 'mousedown'])('recognizes %s after vertical reflow and ignores a sibling pane', (type) => {
    const { onDone } = setup('reflow');
    const pane = document.createElement('div');
    boundary.appendChild(pane);
    for (const target of [pane, boundary]) {
      target.style.overflowY = 'auto';
      target.tabIndex = 0;
      target.focus();
      Object.defineProperty(target, 'scrollHeight', { value: 300 });
      expect(onDone).not.toHaveBeenCalled();
      target.dispatchEvent(new KeyboardEvent(type, { key: 'PageDown', bubbles: true }));
    }
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it.each(['keydown', 'pointerdown', 'mousedown', 'horizontal wheel', 'shift wheel', 'touch'])(
    'yields to %s on an ancestor that gains horizontal overflow outside the original viewport',
    (type) => {
      const { onDone, fireResize } = setup('reflow');
      boundary.style.overflowX = 'auto';
      boundary.tabIndex = 0;
      boundary.focus();
      Object.defineProperty(boundary, 'scrollWidth', { value: 300 });
      if (type === 'touch') {
        boundary.dispatchEvent(
          new TouchEvent('touchstart', { bubbles: true, touches: [{ clientX: 50, clientY: 0 } as Touch] })
        );
        boundary.dispatchEvent(
          new TouchEvent('touchmove', { bubbles: true, touches: [{ clientX: 10, clientY: 0 } as Touch] })
        );
      } else if (type === 'horizontal wheel' || type === 'shift wheel') {
        const shiftKey = type === 'shift wheel';
        boundary.dispatchEvent(
          new WheelEvent('wheel', { bubbles: true, shiftKey, deltaX: shiftKey ? 0 : 10, deltaY: shiftKey ? 10 : 0 })
        );
      } else {
        boundary.dispatchEvent(new KeyboardEvent(type, { bubbles: true, key: 'ArrowRight' }));
      }
      fireResize(200);
      expect(onDone).toHaveBeenCalledTimes(1);
      expect(scrollIntoViewSpy).toHaveBeenCalledTimes(1);
    }
  );

  it.each([
    [30, 10, 100],
    [0, 10, 99.6],
    [0, -10, 0.4],
  ])('releases for chained wheel deltas (%i, %i) at offset %f', (deltaX, deltaY, offset) => {
    const { onDone } = setup('reflow');
    const pane = document.createElement('div');
    container.appendChild(pane);
    pane.style.overflowY = 'auto';
    Object.defineProperty(pane, 'scrollHeight', { value: 200 });
    Object.defineProperty(pane, 'clientHeight', { value: 100 });
    pane.scrollTop = offset;
    pane.dispatchEvent(new WheelEvent('wheel', { bubbles: true, deltaX, deltaY }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('follows the smaller horizontal component of a diagonal touch', () => {
    const { onDone } = setup('reflow');
    boundary.style.overflowX = 'auto';
    Object.defineProperty(boundary, 'scrollWidth', { value: 300 });
    const pane = document.createElement('div');
    container.appendChild(pane);
    pane.style.overflowY = 'auto';
    Object.defineProperty(pane, 'scrollHeight', { value: 200 });
    Object.defineProperty(pane, 'clientHeight', { value: 100 });
    pane.dispatchEvent(
      new TouchEvent('touchstart', { bubbles: true, touches: [{ clientX: 50, clientY: 50 } as Touch] })
    );
    pane.dispatchEvent(
      new TouchEvent('touchmove', { bubbles: true, touches: [{ clientX: 40, clientY: 10 } as Touch] })
    );
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('keeps the pin while a one-pixel pane can still scroll', () => {
    const { onDone } = setup('reflow');
    const pane = document.createElement('div');
    container.appendChild(pane);
    pane.style.overflowY = 'auto';
    Object.defineProperty(pane, 'scrollHeight', { value: 101 });
    Object.defineProperty(pane, 'clientHeight', { value: 100 });
    pane.dispatchEvent(new WheelEvent('wheel', { bubbles: true, deltaY: 1 }));
    expect(onDone).not.toHaveBeenCalled();
    pane.scrollTop = 1;
    pane.dispatchEvent(new WheelEvent('wheel', { bubbles: true, deltaY: 1 }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it.each(['wheel', 'touch'])('follows %s past a pane only when it can chain', (type) => {
    const { onDone } = setup('reflow');
    const pane = document.createElement('div');
    container.appendChild(pane);
    pane.style.overflowY = 'auto';
    Object.defineProperty(pane, 'scrollHeight', { value: 200 });
    Object.defineProperty(pane, 'clientHeight', { value: 100 });
    const scroll = () => {
      if (type === 'wheel') {
        pane.dispatchEvent(new WheelEvent('wheel', { bubbles: true, deltaY: 20 }));
      } else {
        pane.dispatchEvent(
          new TouchEvent('touchstart', { bubbles: true, touches: [{ clientX: 0, clientY: 50 } as Touch] })
        );
        pane.dispatchEvent(
          new TouchEvent('touchmove', { bubbles: true, touches: [{ clientX: 0, clientY: 30 } as Touch] })
        );
      }
    };
    scroll();
    expect(onDone).not.toHaveBeenCalled();
    pane.scrollTop = 100;
    // jsdom does not copy overscroll behavior into computed styles.
    const computedStyle = window.getComputedStyle;
    const styles = jest.spyOn(window, 'getComputedStyle').mockImplementation((node) => {
      const style = computedStyle(node);
      if (node === pane) {
        style.overscrollBehaviorY = 'contain';
      }
      return style;
    });
    scroll();
    styles.mockRestore();
    expect(onDone).not.toHaveBeenCalled();
    scroll();
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('captures resize arrows before the outside splitter consumes them', () => {
    const { onDone } = setup('reflow');
    const splitter = document.createElement('div');
    splitter.setAttribute('role', 'separator');
    splitter.setAttribute('aria-orientation', 'vertical');
    boundary.appendChild(splitter);
    splitter.addEventListener('keydown', (event) => {
      event.preventDefault();
      event.stopPropagation();
    });
    splitter.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    expect(onDone).not.toHaveBeenCalled();
    splitter.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it.each(['wheel', 'mousedown', 'keydown'])('yields to outer page %s in reflow', (type) => {
    const { onDone } = setup('reflow');
    container.focus();
    container.dispatchEvent(new KeyboardEvent(type, { key: 'PageDown', bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('uses the overflowing viewport outside a non-scrolling auto wrapper', () => {
    const { onDone } = setup('overflow');

    container.dispatchEvent(new Event('mousedown'));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('handles document scrolling without yielding to gestures in unrelated regions', () => {
    const { onDone } = setup('document');
    container.dispatchEvent(new Event('wheel', { bubbles: true }));
    expect(onDone).not.toHaveBeenCalled();

    container.focus();
    container.blur();
    expect(document.activeElement).toBe(document.body);
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'PageDown', bubbles: true }));
    expect(onDone).toHaveBeenCalledTimes(1);
  });

  it('cancel stops pinning without reporting done', () => {
    const { onDone, cancel, observer, fireResize } = setup();

    cancel();
    cancel();
    fireResize(100);
    expect(jest.getTimerCount()).toBe(0);
    jest.advanceTimersByTime(SCROLL_PIN_MAX_MS);
    container.dispatchEvent(new Event('wheel'));

    expect(scrollIntoViewSpy).toHaveBeenCalledTimes(1);
    expect(onDone).not.toHaveBeenCalled();
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
  });
});
