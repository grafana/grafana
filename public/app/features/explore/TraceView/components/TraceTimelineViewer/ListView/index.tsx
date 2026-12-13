// Copyright (c) 2017 Uber Technologies, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

import {
  type ReactNode,
  type Ref,
  useEffectEvent,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';

import Positions from './Positions';

export type TListViewProps = {
  ref?: Ref<ListViewHandle>;
  /**
   * Number of elements in the list.
   */
  dataLength: number;
  /**
   * Convert an item key to its index. ListView uses both indexes
   * and keys to handle the addition of new rows.
   */
  getIndexFromKey: (key: string) => number;
  /**
   * Convert an item index to its key. ListView uses both indexes
   * and keys to handle the addition of new rows.
   */
  getKeyFromIndex: (index: number) => string;
  /**
   * Number of items to draw and add to the DOM, initially.
   */
  initialDraw?: number;
  /**
   * Trigger a redraw of the list view.
   */
  redraw: object;
  /**
   * The parent provides fallback height measurements when there is not a
   * rendered element to measure.
   */
  itemHeightGetter: (index: number, key: string) => number;
  /**
   * Function that renders an item; rendered items are added directly to the
   * DOM, they are not wrapped in list item wrapper HTMLElement.
   */
  itemRenderer: (
    itemKey: string,
    style: Record<string, string | number>,
    index: number,
    attributes: Record<string, string>,
    visibleRows: VisibleRows
  ) => ReactNode;
  /**
   * `className` for the HTMLElement that holds the items.
   */
  itemsWrapperClassName?: string;
  /**
   * When adding new items to the DOM, this is the number of items to add above
   * and below the current view. E.g. if list is 100 items and is scrolled
   * halfway down (so items [46, 55] are in view), then when a new range of
   * items is rendered, it will render items `46 - viewBuffer` to
   * `55 + viewBuffer`.
   */
  viewBuffer: number;
  /**
   * The minimum number of items offscreen in either direction; e.g. at least
   * `viewBufferMin` number of items must be off screen above and below the
   * current view, or more items will be rendered.
   */
  viewBufferMin: number;
  /**
   * When `true`, expect the wrapper to have `overflow: visible` and to,
   * essentially, be tall to the point the entire page will end up
   * scrolling as a result of the ListView. Similar to react-virtualized
   * window scroller.
   *
   * - Ref: https://bvaughn.github.io/react-virtualized/#/components/WindowScroller
   * - Ref:https://github.com/bvaughn/react-virtualized/blob/497e2a1942529560681d65a9ef9f5e9c9c9a49ba/docs/WindowScroller.md
   */
  windowScroller?: boolean;
  /**
   * You need to pass in scrollElement when windowScroller is set to false.
   * This element is responsible for tracking scrolling for lazy loading.
   */
  scrollElement?: Element;
};

const DEFAULT_INITIAL_DRAW = 100;

export type ListViewHandle = {
  getViewHeight: () => number;
  getTopVisibleIndex: () => number;
  getBottomVisibleIndex: () => number;
  getRowPosition: (index: number) => { height: number; y: number };
  scrollToIndex: (index: number, headerHeight: number) => void;
};

/** The visible-row queries, read from the render in progress rather than the last committed handle. */
export type VisibleRows = Pick<ListViewHandle, 'getTopVisibleIndex' | 'getBottomVisibleIndex'>;

/** The scroll position and size last measured, shared with the row renderer while it renders. */
class Viewport {
  top = -1;
  height = -1;
  first = 0;
  last = 0;

  update(top: number, height: number, first: number, last: number) {
    this.top = top;
    this.height = height;
    this.first = first;
    this.last = last;
  }
}

function measureRows(
  holder: HTMLDivElement,
  knownHeights: Map<string, number>,
  getIndexFromKey: TListViewProps['getIndexFromKey']
) {
  // A picture-in-picture window has its own HTMLElement constructor.
  const itemWindow = holder.ownerDocument.defaultView ?? window;
  let firstChanged: string | undefined;
  let lastChanged: string | undefined;
  for (const node of holder.childNodes) {
    if (!(node instanceof itemWindow.HTMLElement)) {
      continue;
    }
    const key = node.getAttribute('data-item-key');
    if (!key) {
      // eslint-disable-next-line no-console
      console.warn('itemKey not found');
      continue;
    }
    // The wrapper has an estimated height. The child has the actual height of the span or its details.
    const height = (node.firstElementChild ?? node).clientHeight;
    if (knownHeights.get(key) !== height) {
      knownHeights.set(key, height);
      firstChanged ??= key;
      lastChanged = key;
    }
  }
  if (firstChanged === undefined || lastChanged === undefined) {
    return;
  }
  const first = getIndexFromKey(firstChanged);
  return { first, last: lastChanged === firstChanged ? first : getIndexFromKey(lastChanged) };
}

/** Render the visible trace rows plus a buffer on either side. */
export default function ListView({
  ref,
  dataLength,
  getIndexFromKey,
  getKeyFromIndex,
  initialDraw = DEFAULT_INITIAL_DRAW,
  itemHeightGetter,
  itemRenderer,
  itemsWrapperClassName = '',
  viewBuffer,
  viewBufferMin,
  windowScroller = false,
  scrollElement,
}: TListViewProps) {
  const wrapper = useRef<HTMLDivElement>(null);
  const itemHolder = useRef<HTMLDivElement>(null);
  const windowOffset = useRef(0);
  const [viewport] = useState(() => new Viewport());
  const [positions] = useState(() => new Positions(200));
  const [knownHeights] = useState(() => new Map<string, number>());
  const [drawn, setDrawn] = useState({ start: 0, end: Math.min(initialDraw, dataLength) - 1 });

  const getHeight = (index: number) => {
    const key = getKeyFromIndex(index);
    return knownHeights.get(key) ?? itemHeightGetter(index, key);
  };

  const hasScroller = windowScroller || Boolean(scrollElement);
  const start = hasScroller && drawn.start < dataLength ? drawn.start : 0;
  const end = Math.min(hasScroller ? drawn.end : initialDraw - 1, dataLength - 1);
  positions.profileData(dataLength);
  positions.calcHeights(end, getHeight, start || -1);

  const getTopVisibleIndex = () => positions.findFloorIndex(viewport.top, getHeight);
  const getBottomVisibleIndex = () => positions.findFloorIndex(viewport.top + viewport.height, getHeight);

  useImperativeHandle(ref, () => ({
    getViewHeight: () => viewport.height,
    getTopVisibleIndex,
    getBottomVisibleIndex,
    getRowPosition: (index) => positions.getRowPosition(index, getHeight),
    scrollToIndex(index, headerHeight) {
      if (!scrollElement || !itemHolder.current) {
        return;
      }
      const offset =
        scrollElement.scrollTop +
        itemHolder.current.getBoundingClientRect().top -
        scrollElement.getBoundingClientRect().top;
      const { y } = positions.getRowPosition(index, getHeight);
      // Leave a little context above the focused span.
      scrollElement.scrollTo({ top: y + offset - headerHeight - 80 });
    },
  }));

  const positionList = useEffectEvent((source: 'scroll' | 'layout', heightsChanged = false) => {
    let nextStart = start;
    let nextEnd = end;
    if (hasScroller && (dataLength > 0 || source === 'scroll')) {
      const top = windowScroller ? window.scrollY : (scrollElement?.scrollTop ?? 0);
      const height = windowScroller ? window.innerHeight - windowOffset.current : (scrollElement?.clientHeight ?? 0);
      // Measuring new rows can change the estimates. Keep the drawn window stable until the viewport moves.
      if (source === 'scroll' || top !== viewport.top || height !== viewport.height) {
        viewport.update(
          top,
          height,
          positions.findFloorIndex(top, getHeight),
          positions.findFloorIndex(top + height, getHeight)
        );
      }
      const { first, last } = viewport;
      if (Math.max(0, first - viewBufferMin) < start || Math.min(dataLength - 1, last + viewBufferMin) > end) {
        nextStart = Math.max(0, first - viewBuffer);
        nextEnd = Math.min(dataLength - 1, last + viewBuffer);
      }
    }
    if (heightsChanged || nextStart !== drawn.start || nextEnd !== drawn.end) {
      setDrawn({ start: nextStart, end: nextEnd });
    }
  });

  useLayoutEffect(() => {
    const element = wrapper.current;
    const target = windowScroller ? window : scrollElement;
    if (!element || !target) {
      return;
    }
    if (windowScroller) {
      windowOffset.current = element.getBoundingClientRect().top + document.documentElement.scrollTop;
    }

    let frame: number | undefined;
    const onScroll = () => {
      frame ??= window.requestAnimationFrame(() => {
        frame = undefined;
        positionList('scroll');
      });
    };
    target.addEventListener('scroll', onScroll);
    if (!windowScroller) {
      element.addEventListener('scroll', onScroll);
    }
    return () => {
      target.removeEventListener('scroll', onScroll);
      element.removeEventListener('scroll', onScroll);
      if (frame !== undefined) {
        window.cancelAnimationFrame(frame);
      }
    };
  }, [windowScroller, scrollElement]);

  useLayoutEffect(() => {
    if (!itemHolder.current) {
      return;
    }
    const changed = measureRows(itemHolder.current, knownHeights, getIndexFromKey);
    if (changed) {
      positions.calcHeights(changed.last, getHeight, changed.first);
    }
    positionList('layout', Boolean(changed));
  });

  const visibleRows = { getTopVisibleIndex, getBottomVisibleIndex };
  const items = [];
  for (let i = start; i <= end; i++) {
    const { y: top, height } = positions.getRowPosition(i, getHeight);
    const itemKey = getKeyFromIndex(i);
    items.push(
      itemRenderer(itemKey, { height, top, position: 'absolute' }, i, { 'data-item-key': itemKey }, visibleRows)
    );
  }
  return (
    <div
      ref={wrapper}
      style={windowScroller ? { position: 'relative' } : { position: 'relative', height: '100%', overflowY: 'auto' }}
      data-testid="ListView"
    >
      <div style={{ position: 'relative', height: positions.getEstimatedHeight() }}>
        <div
          style={{ position: 'absolute', top: 0, margin: 0, padding: 0 }}
          className={itemsWrapperClassName}
          ref={itemHolder}
        >
          {items}
        </div>
      </div>
    </div>
  );
}
