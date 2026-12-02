import { type DependencyList, useCallback, useEffect, useRef, useState } from 'react';

export interface Size {
  width: number;
  height: number;
}

/**
 * Measure an element with a ResizeObserver. Returns a ref callback and the latest size. Replaces react-use's
 * useMeasure and react-virtualized-auto-sizer for the simple width/height case.
 */
export function useMeasure<T extends HTMLElement = HTMLElement>(): [(element: T | null) => void, Size] {
  const [size, setSize] = useState<Size>({ width: 0, height: 0 });
  const observerRef = useRef<ResizeObserver | null>(null);

  const ref = useCallback((element: T | null) => {
    observerRef.current?.disconnect();
    if (!element) {
      return;
    }
    observerRef.current = new ResizeObserver(([entry]) => {
      const rect = entry.contentRect;
      setSize({ width: rect.width, height: rect.height });
    });
    observerRef.current.observe(element);
  }, []);

  useEffect(() => () => observerRef.current?.disconnect(), []);

  return [ref, size];
}

/**
 * Run `fn` after `ms` of no change to `deps`. `fn` is captured when `deps` change, so close over anything that
 * should stay fresh (as the callers do). Replaces react-use's useDebounce.
 */
export function useDebounce(fn: () => void, ms: number, deps: DependencyList): void {
  useEffect(() => {
    const id = setTimeout(fn, ms);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
}
