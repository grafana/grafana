import { render, screen } from '@testing-library/react';
import { useLayoutEffect } from 'react';
import uPlot from 'uplot';

import { type FieldConfig, FieldType, MutableDataFrame } from '@grafana/data';
import { type GraphFieldConfig, GraphDrawStyle } from '@grafana/schema';

import { UPlotChart } from './Plot';
import { UPlotConfigBuilder } from './config/UPlotConfigBuilder';
import { type SeriesProps } from './config/UPlotSeriesBuilder';
import { preparePlotData2, getStackingGroups } from './utils';

const setDataMock = jest.fn();
const setSizeMock = jest.fn();
const initializeMock = jest.fn();
const destroyMock = jest.fn();

jest.mock('uplot', () => {
  return jest.fn().mockImplementation(() => {
    return {
      setData: setDataMock,
      setSize: setSizeMock,
      initialize: initializeMock,
      destroy: destroyMock,
    };
  });
});

const mockData = () => {
  const data = new MutableDataFrame();

  data.addField({
    type: FieldType.time,
    name: 'Time',
    values: [1602630000000, 1602633600000, 1602637200000],
    config: {},
  });

  data.addField({
    type: FieldType.number,
    name: 'Value',
    values: [10, 20, 5],
    config: {
      custom: {
        drawStyle: GraphDrawStyle.Line,
      },
    } as FieldConfig<GraphFieldConfig>,
  });

  const config = new UPlotConfigBuilder();
  config.addSeries({} as SeriesProps);
  return { data: data, config };
};

describe('UPlotChart', () => {
  beforeEach(() => {
    // @ts-ignore
    uPlot.mockClear();
    setDataMock.mockClear();
    setSizeMock.mockClear();
    initializeMock.mockClear();
    destroyMock.mockClear();

    jest.spyOn(window, 'requestAnimationFrame');
  });

  it('publishes current inputs before applying updated data to uPlot', () => {
    const { data, config } = mockData();
    let currentInput = 0;
    const observed: number[] = [];
    const { rerender } = render(
      <UPlotChart
        data={preparePlotData2(data, getStackingGroups(data))}
        config={config}
        width={100}
        height={100}
        beforeUpdate={() => {
          currentInput = 1;
        }}
      />
    );
    setDataMock.mockImplementationOnce(() => observed.push(currentInput));
    data.fields[1].values[0] = 42;
    rerender(
      <UPlotChart
        data={preparePlotData2(data, getStackingGroups(data))}
        config={config}
        width={100}
        height={100}
        beforeUpdate={() => {
          currentInput = 42;
        }}
      />
    );
    expect(observed).toEqual([42]);
    expect(uPlot).toHaveBeenCalledTimes(1);
  });

  it('destroys uPlot instance when component unmounts', () => {
    const { data, config } = mockData();

    const { unmount } = render(
      <UPlotChart
        data={preparePlotData2(data, getStackingGroups(data))} // mock
        config={config}
        width={100}
        height={100}
      />
    );

    expect(uPlot).toBeCalledTimes(1);
    unmount();
    expect(destroyMock).toBeCalledTimes(1);
  });

  describe('data update', () => {
    it('skips uPlot reinitialization when there are no field config changes', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))} // mock
          config={config}
          width={100}
          height={100}
        />
      );

      expect(uPlot).toBeCalledTimes(1);

      data.fields[1].values[0] = 1;

      rerender(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))} // changed
          config={config}
          width={100}
          height={100}
        />
      );

      expect(setDataMock).toBeCalledTimes(1);
    });

    it('updates uPlot data when dimensions also change', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={100} height={100} />
      );

      data.fields[1].values[0] = 1;

      rerender(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={200} height={200} />
      );

      expect(setDataMock).toBeCalledTimes(1);
      expect(setSizeMock).toBeCalledTimes(1);
    });
  });

  describe('config update', () => {
    it('skips uPlot intialization for width and height equal 0', async () => {
      const { data, config } = mockData();
      render(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={0} height={0} />
      );

      expect(screen.queryAllByTestId('uplot-main-div')).toHaveLength(1);
      expect(uPlot).not.toBeCalled();
    });

    it('reinitializes uPlot when config changes', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))} // frame
          config={config}
          width={100}
          height={100}
        />
      );

      expect(uPlot).toBeCalledTimes(1);

      const nextConfig = new UPlotConfigBuilder();
      nextConfig.addSeries({} as SeriesProps);

      rerender(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))}
          config={nextConfig}
          width={100}
          height={100}
        />
      );

      expect(destroyMock).toBeCalledTimes(1);
      expect(uPlot).toBeCalledTimes(2);
    });

    it('rebuilds with the new dimensions and data when they change together with config', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={100} height={100} />
      );

      const nextConfig = new UPlotConfigBuilder();
      nextConfig.addSeries({} as SeriesProps);
      data.fields[1].values[0] = 1;
      const nextData = preparePlotData2(data, getStackingGroups(data));

      rerender(<UPlotChart data={nextData} config={nextConfig} width={200} height={200} />);

      expect(destroyMock).toHaveBeenCalledTimes(1);
      expect(uPlot).toHaveBeenCalledTimes(2);
      expect(jest.mocked(uPlot).mock.calls[1][0]).toMatchObject({ width: 200, height: 200 });
      expect(jest.mocked(uPlot).mock.calls[1][1]).toBe(nextData);
      // The new plot already has the new dimensions and data, so they must not be pushed into it again.
      expect(setSizeMock).not.toHaveBeenCalled();
      expect(setDataMock).not.toHaveBeenCalled();
    });

    it('skips uPlot reinitialization when only dimensions change', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))} // frame
          config={config}
          width={100}
          height={100}
        />
      );

      // we wait 1 frame for plugins initialisation logic to finish
      rerender(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))} // frame
          config={config}
          width={200}
          height={200}
        />
      );

      expect(destroyMock).toBeCalledTimes(0);
      expect(uPlot).toBeCalledTimes(1);
      expect(setSizeMock).toBeCalledTimes(1);
    });

    it('updates the rebuilt plot after config changes', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={100} height={100} />
      );

      const nextConfig = new UPlotConfigBuilder();
      nextConfig.addSeries({} as SeriesProps);

      rerender(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))}
          config={nextConfig}
          width={100}
          height={100}
        />
      );

      expect(destroyMock).toHaveBeenCalledTimes(1);
      expect(uPlot).toHaveBeenCalledTimes(2);

      data.fields[1].values[0] = 1;

      rerender(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))}
          config={nextConfig}
          width={200}
          height={200}
        />
      );

      // All instances share the method mocks, so check which instance received each call.
      const rebuiltPlot = jest.mocked(uPlot).mock.results[1].value;
      expect(setSizeMock.mock.contexts).toHaveLength(1);
      expect(setSizeMock.mock.contexts[0]).toBe(rebuiltPlot);
      expect(setDataMock.mock.contexts).toHaveLength(1);
      expect(setDataMock.mock.contexts[0]).toBe(rebuiltPlot);
    });

    it('does not update the destroyed plot after config changes with zero dimensions', () => {
      const { data, config } = mockData();

      const { rerender } = render(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={100} height={100} />
      );

      const nextConfig = new UPlotConfigBuilder();
      nextConfig.addSeries({} as SeriesProps);

      rerender(
        <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={nextConfig} width={0} height={0} />
      );

      expect(destroyMock).toHaveBeenCalledTimes(1);
      expect(uPlot).toHaveBeenCalledTimes(1);

      data.fields[1].values[0] = 1;

      rerender(
        <UPlotChart
          data={preparePlotData2(data, getStackingGroups(data))}
          config={nextConfig}
          width={200}
          height={200}
        />
      );

      expect(setSizeMock).not.toHaveBeenCalled();
      expect(setDataMock).not.toHaveBeenCalled();
    });
  });

  describe('plot lifecycle timing', () => {
    function LayoutEffectProbe({ onLayoutEffect }: { onLayoutEffect: () => void }) {
      useLayoutEffect(onLayoutEffect);
      return null;
    }

    // uPlot copies its hooks at construction and fires `ready` in a microtask afterwards. Plugins
    // (e.g. AnnotationsPlugin) rely on no render landing in between, which only holds while the plot is
    // constructed in the same commit's layout phase. Constructing it in a passive effect caused annotations
    // to intermittently never render.
    it('has constructed uPlot by the time sibling layout effects run, on mount and on config change', () => {
      const { data, config } = mockData();
      const plotsConstructedAtLayoutEffect: number[] = [];
      const recordPlotCount = () => {
        plotsConstructedAtLayoutEffect.push(jest.mocked(uPlot).mock.calls.length);
      };

      const { rerender } = render(
        <>
          <UPlotChart data={preparePlotData2(data, getStackingGroups(data))} config={config} width={100} height={100} />
          <LayoutEffectProbe onLayoutEffect={recordPlotCount} />
        </>
      );

      const nextConfig = new UPlotConfigBuilder();
      nextConfig.addSeries({} as SeriesProps);

      rerender(
        <>
          <UPlotChart
            data={preparePlotData2(data, getStackingGroups(data))}
            config={nextConfig}
            width={100}
            height={100}
          />
          <LayoutEffectProbe onLayoutEffect={recordPlotCount} />
        </>
      );

      // The probe runs after the layout effects of UPlotChart and before its passive effects. If a passive effect
      // constructs uPlot, the probe records [0, 1].
      expect(plotsConstructedAtLayoutEffect).toEqual([1, 2]);
    });
  });
});
