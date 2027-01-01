import { createTheme, FieldType, toDataFrame } from '@grafana/data';

import { prepareCandlestickFields } from './fields';
import { type Options, VizDisplayMode } from './panelcfg.gen';

const theme = createTheme();

// prepareCandlestickFields mutates the frame it is handed: it pushes synthesized fields onto
// it and writes `state` back onto each one, so every test needs a frame of its own.
const ohlcvFrame = () =>
  toDataFrame({
    fields: [
      { name: 'time', values: [1, 2, 3] },
      { name: 'low', values: [4, 5, 6] },
      { name: 'high', values: [7, 8, 9] },
      { name: 'open', values: [4, 5, 6] },
      { name: 'close', values: [7, 8, 9] },
      { name: 'volume', values: [70, 80, 90] },
      { name: 'extra', values: [10, 20, 30] },
    ],
  });

describe('Candlestick data', () => {
  const options = {} as Options;

  it('require a time field', () => {
    const info = prepareCandlestickFields(
      [
        toDataFrame({
          name: 'hello',
          columns: ['a', 'b', 'c'],
          rows: [
            ['A', 2, 3],
            ['B', 4, 5],
            ['C', 6, 7],
          ],
        }),
      ],
      options,
      theme
    );
    expect(info).toBeNull();
  });

  it('returns null when the time field has null values (#130379)', () => {
    const info = prepareCandlestickFields(
      [
        toDataFrame({
          refId: 'A',
          fields: [
            { name: 'time', type: FieldType.time, values: [1, null, 3] },
            { name: 'open', type: FieldType.number, values: [4, 5, 6] },
            { name: 'close', type: FieldType.number, values: [7, 8, 9] },
          ],
        }),
      ],
      options,
      theme
    );
    expect(info).toBeNull();
  });

  it('will match common names by default', () => {
    const info = prepareCandlestickFields(
      [
        toDataFrame({
          fields: [
            { name: 'time', values: [1] },
            { name: 'a', values: [1] },
            { name: 'min', values: [1] },
            { name: 'MAX', values: [1] },
            { name: 'v', values: [1] },
          ],
        }),
      ],
      options,
      theme
    );
    expect(info?.names).toEqual({ open: 'a', high: 'MAX', low: 'min', close: 'Next open', volume: 'v' });
  });

  it('will support simple timeseries (poorly)', () => {
    const info = prepareCandlestickFields(
      [
        toDataFrame({
          fields: [
            {
              name: 'time',
              values: [1, 2, 3],
            },
            {
              name: 'value',
              values: [4, 5, 6],
            },
          ],
        }),
      ],
      options,
      theme
    )!;

    expect(info.names).toEqual({ open: 'value', high: 'value', low: 'value', close: 'Next open' });

    // high and low fall back to the open field itself, which is the identity volume-only
    // mode later relies on to decide whether unmapping them may drop a field
    expect(info.high).toBe(info.open);
    expect(info.low).toBe(info.open);
    expect(info.close).not.toBe(info.open);

    // the synthesized close is rendered alongside the single incoming value field
    expect(info.frame.fields.map((f) => f.name)).toEqual(['time', 'value', 'Next open']);

    // close is open offset by one, duplicating the last point
    expect(info.open?.values).toEqual([4, 5, 6]);
    expect(info.close?.values).toEqual([5, 6, 6]);
  });

  it('will create open from previous close', () => {
    const info = prepareCandlestickFields(
      [
        toDataFrame({
          fields: [
            {
              name: 'time',
              values: [1, 2, 3, 4, 5],
            },
            {
              name: 'close',
              values: [1, 2, 3, 4, 5],
            },
          ],
        }),
      ],
      options,
      theme
    )!;

    expect(info.open!.values).toEqual([1, 1, 2, 3, 4]);
    expect(info.close!.values).toEqual([1, 2, 3, 4, 5]);
  });

  it('will unmap high & low fields in volume-only mode', () => {
    const options = {
      mode: VizDisplayMode.Volume,
      includeAllFields: true,
    } as Options;

    const info = prepareCandlestickFields([ohlcvFrame()], options, theme)!;

    // high and low are unmapped, the rest keep pointing at the like-named fields
    expect(info.names).toEqual({ open: 'open', close: 'close', volume: 'volume' });

    // includeAllFields: true, so the now-unmapped high and low are still rendered,
    // as is the never-mapped extra field
    expect(info.frame.fields.map((f) => f.name)).toEqual(['time', 'low', 'high', 'open', 'close', 'volume', 'extra']);
  });

  it('will unmap volume field in candles-only mode', () => {
    const options = {
      mode: VizDisplayMode.Candles,
      includeAllFields: false,
    } as Options;

    const info = prepareCandlestickFields([ohlcvFrame()], options, theme)!;

    // volume is unmapped, the rest keep pointing at the like-named fields
    expect(info.names).toEqual({ open: 'open', high: 'high', low: 'low', close: 'close' });

    // includeAllFields: false, so the now-unmapped volume is dropped along with the
    // never-mapped extra field
    expect(info.frame.fields.map((f) => f.name)).toEqual(['time', 'open', 'high', 'low', 'close']);
  });

  it("will not remove open field from frame when it's also mapped to high in volume-only mode", () => {
    const options = {
      mode: VizDisplayMode.Volume,
      includeAllFields: false,
    } as Options;

    const info = prepareCandlestickFields(
      [
        toDataFrame({
          fields: [
            {
              name: 'time',
              values: [1, 2, 3],
            },
            {
              name: 'open',
              values: [4, 5, 6],
            },
            {
              name: 'close',
              values: [7, 8, 9],
            },
            {
              name: 'volume',
              values: [70, 80, 90],
            },
            {
              name: 'extra',
              values: [10, 20, 30],
            },
          ],
        }),
      ],
      options,
      theme
    )!;

    expect(info.names).toEqual({ open: 'open', close: 'close', volume: 'volume' });

    // open is the field high and low fell back to, so unmapping them for volume-only mode
    // must not take open out of the frame with them; extra is dropped as it is unmapped
    expect(info.frame.fields.map((f) => f.name)).toEqual(['time', 'open', 'close', 'volume']);
  });

  it('enumerates seriesIndex from 0 over the value fields, leaving time unused', () => {
    const options = { includeAllFields: true } as Options;

    const info = prepareCandlestickFields([ohlcvFrame()], options, theme)!;

    expect(info.frame.fields.map((f) => [f.name, f.state?.seriesIndex])).toEqual([
      ['time', -1],
      ['low', 0],
      ['high', 1],
      ['open', 2],
      ['close', 3],
      ['volume', 4],
      ['extra', 5],
    ]);
  });
});
