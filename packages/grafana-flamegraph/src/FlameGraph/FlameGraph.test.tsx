import { fireEvent, render, screen } from '@testing-library/react';
import { type ComponentProps, useRef } from 'react';

import { createDataFrame } from '@grafana/data';

import { ColorScheme, PaneView, ViewMode } from '../types';

import FlameGraph from './FlameGraph';
import { FlameGraphDataContainer } from './dataTransform';
import { data } from './testData/dataNestedSet';

import 'jest-canvas-mock';

jest.mock('react-use', () => {
  const reactUse = jest.requireActual('react-use');
  return {
    ...reactUse,
    useMeasure: () => {
      const ref = useRef(null);
      return [ref, { width: 1600 }];
    },
  };
});

describe('FlameGraph', () => {
  function setup(props?: Partial<ComponentProps<typeof FlameGraph>>) {
    const flameGraphData = createDataFrame(data);
    const container = new FlameGraphDataContainer(flameGraphData, { collapsing: true });

    const setRangeMin = jest.fn();
    const setRangeMax = jest.fn();
    const onItemFocused = jest.fn();
    const onSandwich = jest.fn();
    const onFocusPillClick = jest.fn();
    const onSandwichPillClick = jest.fn();

    const renderResult = render(
      <FlameGraph
        data={container}
        rangeMin={0}
        rangeMax={1}
        setRangeMin={setRangeMin}
        setRangeMax={setRangeMax}
        onItemFocused={onItemFocused}
        textAlign={'left'}
        symbolLabel={'full'}
        onTextAlignChange={jest.fn()}
        onSymbolLabelChange={jest.fn()}
        onSandwich={onSandwich}
        onFocusPillClick={onFocusPillClick}
        onSandwichPillClick={onSandwichPillClick}
        colorScheme={ColorScheme.ValueBased}
        onColorSchemeChange={jest.fn()}
        isDiffMode={false}
        viewMode={ViewMode.Single}
        paneView={PaneView.FlameGraph}
        search={''}
        collapsedMap={container.getCollapsedMap()}
        setCollapsedMap={() => {}}
        {...props}
      />
    );
    return {
      renderResult,
      mocks: {
        setRangeMax,
        setRangeMin,
        onItemFocused,
        onSandwich,
        onFocusPillClick,
        onSandwichPillClick,
      },
    };
  }

  it('should render without error', async () => {
    setup();
  });

  it('should render correctly', async () => {
    setup({ symbolLabel: 'name' });

    const canvas = screen.getByTestId('flameGraph') as HTMLCanvasElement;
    const ctx = canvas!.getContext('2d');
    const calls = ctx!.__getDrawCalls();
    expect(calls).toMatchSnapshot();
  });

  it('keeps function names independent of alignment', () => {
    const onTextAlignChange = jest.fn();
    const onSymbolLabelChange = jest.fn();
    setup({ textAlign: 'right', symbolLabel: 'name', onTextAlignChange, onSymbolLabelChange });

    expect(screen.getByRole('radio', { name: 'Align text right' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Show function name' })).toBeChecked();

    fireEvent.click(screen.getByRole('radio', { name: 'Align text left' }));
    expect(onTextAlignChange).toHaveBeenCalledWith('left');
    expect(onSymbolLabelChange).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('radio', { name: 'Show full symbol' }));
    expect(onSymbolLabelChange).toHaveBeenCalledWith('full');
  });

  function drawnTexts() {
    const canvas = screen.getByTestId('flameGraph') as HTMLCanvasElement;
    return canvas
      .getContext('2d')!
      .__getDrawCalls()
      .flatMap((call) => (call.type === 'fillText' ? [call.props.text] : []));
  }

  it('draws the full symbol when the import path is shown', () => {
    setup({ textAlign: 'right', symbolLabel: 'full' });

    expect(drawnTexts()).toContain('github.com/weaveworks/common/middleware.Instrument.Wrap.func1 (5.51 Bil)');
  });

  it('draws the function name without the import path when text is right aligned', () => {
    setup({ textAlign: 'right', symbolLabel: 'name' });

    const texts = drawnTexts();
    expect(texts).toContain('middleware.Instrument.Wrap.func1 (5.51 Bil)');
    expect(texts).not.toContain('github.com/weaveworks/common/middleware.Instrument.Wrap.func1 (5.51 Bil)');
  });

  it('should render metadata', async () => {
    setup();
    expect(screen.getByText('16.5 Bil | 16.5 Bil samples (Count)')).toBeDefined();
  });

  it('shows the share of the profile matched by the search', () => {
    setup({ matchedLabels: new Set(['total']) });
    expect(screen.getByText(/100% of total/)).toBeInTheDocument();
  });

  it('hides the search share in diff mode', () => {
    setup({ matchedLabels: new Set(['total']), isDiffMode: true });
    expect(screen.queryByText(/of total/)).not.toBeInTheDocument();
  });

  it('should render context menu + extra items', async () => {
    const event = new MouseEvent('click', { bubbles: true });
    Object.defineProperty(event, 'offsetX', { get: () => 10 });
    Object.defineProperty(event, 'offsetY', { get: () => 10 });
    Object.defineProperty(HTMLCanvasElement.prototype, 'clientWidth', { configurable: true, value: 500 });

    setup({
      getExtraContextMenuButtons: (clickedItemData, data, state) => {
        expect(clickedItemData).toMatchObject({ posX: 0, posY: 0, label: 'total' });
        expect(data.length).toEqual(1101);
        expect(state).toEqual({
          viewMode: ViewMode.Single,
          paneView: PaneView.FlameGraph,
          isDiff: false,
          isSandwich: false,
          search: '',
          collapseConfig: undefined,
        });
        return [{ label: 'test extra item', icon: 'eye', onClick: () => {} }];
      },
    });
    const canvas = screen.getByTestId('flameGraph') as HTMLCanvasElement;
    expect(canvas).toBeInTheDocument();
    expect(screen.queryByTestId('contextMenu')).not.toBeInTheDocument();

    fireEvent(canvas, event);
    expect(screen.getByTestId('contextMenu')).toBeInTheDocument();
    expect(screen.getByText('test extra item')).toBeInTheDocument();
  });

  it('should report isSandwich as true to extra context menu items in sandwich view', async () => {
    const event = new MouseEvent('click', { bubbles: true });
    Object.defineProperty(event, 'offsetX', { get: () => 10 });
    Object.defineProperty(event, 'offsetY', { get: () => 10 });
    Object.defineProperty(HTMLCanvasElement.prototype, 'clientWidth', { configurable: true, value: 500 });

    let observedIsSandwich: boolean | undefined;
    setup({
      sandwichItem: 'runtime.mallocgc',
      getExtraContextMenuButtons: (_clickedItemData, _data, state) => {
        observedIsSandwich = state.isSandwich;
        return [{ label: 'test extra item', icon: 'eye', onClick: () => {} }];
      },
    });

    // Sandwich view renders separate callers and callees canvases; click the callees
    // canvas whose root is the sandwiched function.
    const canvases = screen.getAllByTestId('flameGraph');
    fireEvent(canvases[canvases.length - 1], event);

    expect(screen.getByTestId('contextMenu')).toBeInTheDocument();
    expect(screen.getByText('test extra item')).toBeInTheDocument();
    expect(observedIsSandwich).toBe(true);
  });
});
