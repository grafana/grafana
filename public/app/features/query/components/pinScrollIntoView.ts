/**
 * How long the layout must stay quiet (no resizes) before the pinned element is considered
 * settled. Exported for tests.
 */
export const SCROLL_PIN_SETTLE_MS = 1500;
export const SCROLL_PIN_MAX_MS = 5000;

const scrollKeys = new Set([
  'ArrowLeft',
  'ArrowRight',
  'ArrowUp',
  'ArrowDown',
  'PageUp',
  'PageDown',
  'Home',
  'End',
  ' ',
]);

function canScroll(element: Element, horizontal = false) {
  const style = getComputedStyle(element);
  return ['auto', 'scroll', 'overlay'].includes((horizontal ? style.overflowX : style.overflowY) || style.overflow);
}

function hasOverflow(node: Element, horizontal: boolean) {
  const overflow = horizontal ? node.scrollWidth > node.clientWidth : node.scrollHeight > node.clientHeight;
  return overflow && (node === node.ownerDocument.documentElement || canScroll(node, horizontal));
}

function getScrollContainer(element: HTMLElement): HTMLElement {
  // PanelDataPane wraps ScrollContainer directly. Its viewport may not overflow yet
  // while editors load, and inner layout wrappers can also have overflow: auto.
  const boundary = element.closest('[data-panel-tab-scroll-boundary]');
  const root = element.ownerDocument.documentElement;
  let viewport: HTMLElement | undefined;
  let pendingViewport: HTMLElement | undefined;
  for (let ancestor = element.parentElement; ancestor && ancestor !== boundary; ancestor = ancestor.parentElement) {
    if (!canScroll(ancestor)) {
      continue;
    }
    if (ancestor.scrollHeight > ancestor.clientHeight) {
      if (!boundary) {
        return ancestor;
      }
      viewport = ancestor;
    }
    if (boundary) {
      pendingViewport = ancestor;
    }
  }
  return viewport ?? pendingViewport ?? root;
}

/**
 * Scrolls an element into view and keeps it pinned there while surrounding content finishes
 * loading. A single scroll is not enough when siblings render asynchronously (e.g. query rows
 * loading their datasource editors): content above the element grows after the scroll and pushes
 * it away, leaving the viewport at a stale offset.
 *
 * Re-pinning is driven by a ResizeObserver on the element's parent and ends — calling `onDone` —
 * when the layout settles, the deadline expires, or the user takes over.
 *
 * Returns a cancel function that stops pinning without calling `onDone` (for unmount).
 */
export function pinScrollIntoView(element: HTMLElement, onDone?: () => void): () => void {
  const deadline = performance.now() + SCROLL_PIN_MAX_MS;
  const container = getScrollContainer(element);
  const doc = element.ownerDocument;
  const boundary = element.closest('[data-panel-tab-scroll-boundary]');
  let touch: Touch | undefined;
  const content = element.parentElement;
  element.scrollIntoView({ behavior: 'smooth', block: 'start' });

  let settleTimer: ReturnType<typeof setTimeout> | undefined;
  let resizeObserver: ResizeObserver | undefined;

  let stopped = false;
  const stop = () => {
    if (stopped) {
      return;
    }
    stopped = true;
    clearTimeout(settleTimer);
    resizeObserver?.disconnect();
    container.removeEventListener('wheel', onGesture);
    container.removeEventListener('touchmove', onGesture);
    container.removeEventListener('pointerdown', onGesture, true);
    container.removeEventListener('mousedown', onGesture, true);
    container.removeEventListener('keydown', onKeyDown);
    if (boundary) {
      doc.removeEventListener('touchstart', onTouchStart, true);
      doc.removeEventListener('wheel', onOuterGesture);
      doc.removeEventListener('touchmove', onOuterGesture);
      doc.removeEventListener('keydown', onKeyDown);
      doc.removeEventListener('keydown', onSplitterKeyDown, true);
      doc.removeEventListener('pointerdown', onOuterGesture, true);
      doc.removeEventListener('mousedown', onOuterGesture, true);
    }
  };

  const finish = () => {
    if (!stopped) {
      stop();
      onDone?.();
    }
  };

  const isViewport = (target: EventTarget | null) =>
    target === container ||
    (target === doc.body &&
      (container === doc.documentElement ||
        (boundary && (hasOverflow(doc.documentElement, false) || hasOverflow(doc.documentElement, true))))) ||
    (boundary &&
      target instanceof Element &&
      target.contains(boundary) &&
      (hasOverflow(target, false) || hasOverflow(target, true)));

  const onSplitterKeyDown = (event: KeyboardEvent) => {
    const target = event.target;
    if (
      !(target instanceof Element) ||
      !target.matches('[role="separator"]') ||
      !target.parentElement?.contains(element)
    ) {
      return;
    }
    const orientation = target.getAttribute('aria-orientation');
    if (
      (orientation !== 'horizontal' && (event.key === 'ArrowLeft' || event.key === 'ArrowRight')) ||
      (orientation !== 'vertical' && (event.key === 'ArrowUp' || event.key === 'ArrowDown'))
    ) {
      finish();
    }
  };

  const onTouchStart = (event: TouchEvent) => {
    touch = event.touches[0];
  };

  const onOuterGesture = (event: Event) => {
    const target = event.target;
    if (!(target instanceof Element)) {
      return;
    }
    if (event.type !== 'wheel' && event.type !== 'touchmove') {
      if (isViewport(target) || target.closest('[role="separator"]')?.parentElement?.contains(element)) {
        finish();
      }
      return;
    }
    if (event.defaultPrevented) {
      return;
    }

    let dx = 0;
    let dy = 0;
    if (event instanceof WheelEvent) {
      dx = event.deltaX || (event.shiftKey ? event.deltaY : 0);
      dy = event.shiftKey ? 0 : event.deltaY;
    } else if (typeof TouchEvent !== 'undefined' && event instanceof TouchEvent) {
      const next = event.touches[0];
      if (touch && next) {
        dx = touch.clientX - next.clientX;
        dy = touch.clientY - next.clientY;
      }
      touch = next;
    }

    // Each axis can chain independently through a different set of panes.
    const reachesViewport = (horizontal: boolean, delta: number) => {
      for (let node: Element | null = target; node; node = node.parentElement) {
        if (!hasOverflow(node, horizontal) && (delta !== 0 || !hasOverflow(node, true))) {
          continue;
        }
        if (node.contains(element)) {
          return true;
        }
        const offset = horizontal ? node.scrollLeft : node.scrollTop;
        const limit = horizontal ? node.scrollWidth - node.clientWidth : node.scrollHeight - node.clientHeight;
        // Offsets can be fractional while the dimensions used for the limit are rounded.
        const tolerance = Math.min(1, limit / 2);
        if (!delta || (delta < 0 ? offset > tolerance : limit - offset > tolerance)) {
          return false;
        }
        const style = getComputedStyle(node);
        const behavior =
          (horizontal ? style.overscrollBehaviorX : style.overscrollBehaviorY) || style.overscrollBehavior;
        if (behavior === 'contain' || behavior === 'none') {
          return false;
        }
      }
      return false;
    };
    if (((dy || !dx) && reachesViewport(false, dy)) || (dx && reachesViewport(true, dx))) {
      finish();
    }
  };

  const onGesture = (event: Event) => {
    if (
      container !== doc.documentElement ||
      isViewport(event.target) ||
      (event.target instanceof Node && content?.contains(event.target))
    ) {
      finish();
    }
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (
      isViewport(event.target) &&
      event.target === doc.activeElement &&
      scrollKeys.has(event.key) &&
      !event.defaultPrevented &&
      !event.altKey &&
      !event.metaKey &&
      !event.ctrlKey
    ) {
      finish();
    }
  };

  const restartSettleTimer = () => {
    clearTimeout(settleTimer);
    const remaining = deadline - performance.now();
    settleTimer = setTimeout(finish, Math.min(SCROLL_PIN_SETTLE_MS, remaining));
  };

  restartSettleTimer();

  if (content && typeof ResizeObserver !== 'undefined') {
    // Re-pin only on actual height changes, comparing against the height measured at pin start.
    // ResizeObserver reports an initial observation right after observe(): when content already
    // grew in that same frame (cached editors loading instantly on a re-add), the comparison lets
    // that first callback correct the scroll; otherwise it's a no-op that leaves the animation
    // alone.
    let lastHeight = content.getBoundingClientRect().height;
    resizeObserver = new ResizeObserver((entries) => {
      if (stopped) {
        return;
      }
      // A resize can be delivered before an overdue timeout runs.
      if (performance.now() >= deadline) {
        finish();
        return;
      }
      const entry = entries[entries.length - 1];
      const height = entry.borderBoxSize?.[0]?.blockSize ?? entry.contentRect.height;
      if (height === lastHeight) {
        return;
      }
      lastHeight = height;
      // Smooth re-pins re-target the in-flight animation from the current position, so the
      // navigation stays one continuous glide chasing the row instead of jump-cutting to it.
      element.scrollIntoView({ behavior: 'smooth', block: 'start' });
      restartSettleTimer();
    });
    resizeObserver.observe(content);
  }

  // Smooth scrolling generates scroll events itself. Capture drag starts before editors consume them.
  container.addEventListener('wheel', onGesture, { passive: true });
  container.addEventListener('touchmove', onGesture, { passive: true });
  container.addEventListener('pointerdown', onGesture, true);
  container.addEventListener('mousedown', onGesture, true);
  container.addEventListener('keydown', onKeyDown);
  if (boundary) {
    doc.addEventListener('touchstart', onTouchStart, { capture: true, passive: true });
    doc.addEventListener('wheel', onOuterGesture, { passive: true });
    doc.addEventListener('touchmove', onOuterGesture, { passive: true });
    doc.addEventListener('keydown', onKeyDown);
    doc.addEventListener('keydown', onSplitterKeyDown, true);
    doc.addEventListener('pointerdown', onOuterGesture, true);
    doc.addEventListener('mousedown', onOuterGesture, true);
  }

  return stop;
}
