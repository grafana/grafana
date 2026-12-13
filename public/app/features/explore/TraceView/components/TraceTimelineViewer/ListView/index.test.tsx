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

import { act, fireEvent, render, screen } from '@testing-library/react';
import * as React from 'react';

import ListView, { type ListViewHandle, type TListViewProps } from './index';

const DATA_LENGTH = 10;

function getHeight(index: number) {
  return index * 2 + 2;
}

function Item(props: React.HTMLProps<HTMLDivElement>) {
  const { children, ...rest } = props;
  return <div {...rest}>{children}</div>;
}

const renderItem: TListViewProps['itemRenderer'] = (itemKey, styles, itemIndex, attrs) => {
  return (
    <Item key={itemKey} style={styles} {...attrs} data-testid="item">
      {itemIndex}
    </Item>
  );
};

const props = {
  dataLength: DATA_LENGTH,
  getIndexFromKey: Number,
  getKeyFromIndex: String,
  initialDraw: 5,
  itemHeightGetter: getHeight,
  itemRenderer: renderItem,
  itemsWrapperClassName: 'SomeClassName',
  viewBuffer: 10,
  viewBufferMin: 5,
  windowScroller: true,
  redraw: {},
};

describe('<ListView />', () => {
  beforeEach(() => {
    render(<ListView {...props} />);
  });

  it('renders without exploding', () => {
    expect(screen.getByTestId('ListView')).toBeInTheDocument();
  });

  it('renders the correct number of items', () => {
    expect(screen.getAllByTestId('item').length).toBe(DATA_LENGTH);
  });
});

describe('<ListView /> scrolling', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    jest.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(20);
  });

  afterEach(() => {
    jest.restoreAllMocks();
    jest.useRealTimers();
  });

  it('renders the buffered rows for the current scroll element after it changes', () => {
    const first = document.createElement('div');
    const second = document.createElement('div');
    const listProps = {
      ...props,
      windowScroller: false,
      dataLength: 100,
      itemHeightGetter: () => 20,
      viewBuffer: 2,
      viewBufferMin: 1,
    };
    const { rerender } = render(<ListView {...listProps} scrollElement={first} />);
    expect(screen.getByText('0')).toBeInTheDocument();

    rerender(<ListView {...listProps} scrollElement={second} />);
    second.scrollTop = 805;
    fireEvent.scroll(second);
    act(() => {
      jest.runOnlyPendingTimers();
    });

    expect(screen.getAllByTestId('item').map((row) => row.textContent)).toEqual(['38', '39', '40', '41', '42', '43']);
    second.scrollTop = 5;
    fireEvent.scroll(first);
    act(() => {
      jest.runOnlyPendingTimers();
    });
    expect(screen.getByText('40')).toBeInTheDocument();
  });

  it('cancels a pending scroll frame on unmount', () => {
    const scrollElement = document.createElement('div');
    const { unmount } = render(<ListView {...props} windowScroller={false} scrollElement={scrollElement} />);
    const request = jest.spyOn(window, 'requestAnimationFrame');
    const cancel = jest.spyOn(window, 'cancelAnimationFrame');
    fireEvent.scroll(scrollElement);
    fireEvent.scroll(scrollElement);
    expect(request).toHaveBeenCalledTimes(1);
    unmount();
    expect(cancel).toHaveBeenCalledWith(request.mock.results[0].value);
  });
});

// A Document Picture-in-Picture window (the Grafana Assistant pop-out) is another realm, as an iframe is: its
// elements fail this window's `instanceof HTMLElement`.
describe('<ListView /> in another window', () => {
  it('measures the rendered rows', () => {
    const iframe = document.createElement('iframe');
    document.body.appendChild(iframe);
    const otherWindow = iframe.contentDocument!.defaultView!;
    const container = otherWindow.document.body.appendChild(otherWindow.document.createElement('div'));
    // every rendered row is 50px tall
    const clientHeight = jest.spyOn(otherWindow.HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(50);
    const listView = React.createRef<ListViewHandle>();

    const { unmount } = render(<ListView {...props} ref={listView} />, { container });

    // measured: rows 0 to 2 are 50px each, rather than the estimated 2, 4 and 6px
    expect(listView.current?.getRowPosition(3).y).toBe(150);
    // Unmount before the iframe goes, or React cannot remove the list from it.
    unmount();
    clientHeight.mockRestore();
    iframe.remove();
  });
});

describe('<ListView /> visible rows while rows are added', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    jest.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(100);
  });

  afterEach(() => {
    jest.restoreAllMocks();
    jest.useRealTimers();
  });

  it('answers the row renderer from the render in progress', () => {
    const scrollElement = document.createElement('div');
    const withKeys = (keys: string[]) => ({
      dataLength: keys.length,
      getIndexFromKey: (key: string) => keys.indexOf(key),
      getKeyFromIndex: (index: number) => {
        if (index >= keys.length) {
          throw new Error('no row ' + index);
        }
        return keys[index];
      },
    });
    const bottomIndexes: number[] = [];
    const itemRenderer: TListViewProps['itemRenderer'] = (itemKey, styles, itemIndex, attrs, visibleRows) => {
      bottomIndexes.push(visibleRows.getBottomVisibleIndex());
      return (
        <Item key={itemKey} style={styles} {...attrs} data-testid="item">
          {itemIndex}
        </Item>
      );
    };
    const listProps = {
      ...props,
      windowScroller: false,
      itemRenderer,
      itemHeightGetter: () => 10,
      viewBuffer: 100,
      viewBufferMin: 50,
    };
    const oldKeys = Array.from({ length: 30 }, (_, i) => 'old' + i);
    const { rerender } = render(<ListView {...listProps} {...withKeys(oldKeys)} scrollElement={scrollElement} />);
    scrollElement.scrollTop = 2500;
    fireEvent.scroll(scrollElement);
    act(() => {
      jest.runOnlyPendingTimers();
    });

    // 1,000 unmeasured rows now come before the rows that were scrolled to.
    const newKeys = [...Array.from({ length: 1000 }, (_, i) => 'new' + i), ...oldKeys];
    bottomIndexes.length = 0;
    rerender(<ListView {...listProps} {...withKeys(newKeys)} scrollElement={scrollElement} />);
    expect(bottomIndexes[0]).toBeGreaterThan(200);
  });
});
