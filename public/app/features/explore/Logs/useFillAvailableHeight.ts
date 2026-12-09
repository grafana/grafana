import { useLayoutEffect, useState } from 'react';

/**
 * Returns the height `element` needs so that the content of `scrollElement` fits without scrolling,
 * or undefined until both elements are available.
 */
export function useFillAvailableHeight(scrollElement?: HTMLElement, element?: HTMLElement | null) {
  const [height, setHeight] = useState<number | undefined>(undefined);

  useLayoutEffect(() => {
    if (!scrollElement || !element) {
      return;
    }

    const measure = () => setHeight(getAvailableHeight(scrollElement, element));

    // The scroll element resizes with the viewport, its children whenever content above or below changes.
    const observer = new ResizeObserver(measure);
    observer.observe(scrollElement);
    for (const child of Array.from(scrollElement.children)) {
      observer.observe(child);
    }
    measure();

    return () => observer.disconnect();
  }, [scrollElement, element]);

  return scrollElement && element ? height : undefined;
}

function getAvailableHeight(scrollElement: HTMLElement, element: HTMLElement) {
  const scrollRect = scrollElement.getBoundingClientRect();
  const elementRect = element.getBoundingClientRect();

  const top = elementRect.top - (scrollRect.top + scrollElement.clientTop) + scrollElement.scrollTop;
  // Measured from the end of the content rather than scrollHeight, which can't report free space.
  const below = getContentBottom(scrollElement) - elementRect.bottom;

  return Math.max(0, Math.floor(scrollElement.clientHeight - top - below));
}

function getContentBottom(scrollElement: HTMLElement) {
  let bottom = 0;
  for (const child of Array.from(scrollElement.children)) {
    const marginBottom = parseFloat(getComputedStyle(child).marginBottom) || 0;
    bottom = Math.max(bottom, child.getBoundingClientRect().bottom + marginBottom);
  }
  return bottom + (parseFloat(getComputedStyle(scrollElement).paddingBottom) || 0);
}
