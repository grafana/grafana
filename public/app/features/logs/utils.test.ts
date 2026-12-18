import saveAs from 'file-saver';

import {
  type AbsoluteTimeRange,
  FieldType,
  type Labels,
  LogLevel,
  type LogRowModel,
  type LogsModel,
  LogsSortOrder,
  MutableDataFrame,
  type DataFrame,
  toDataFrame,
  DataFrameType,
} from '@grafana/data';
import {
  filterFieldsByNameTransformer,
  mockTransformationsRegistry,
  organizeFieldsTransformer,
} from '@grafana/data/internal';
import { FlagKeys } from '@grafana/runtime/internal';
import { getMockFrames } from 'app/features/loki-helpers/mocks';
import { extractFieldsTransformer } from 'app/features/transformers/extractFields/extractFields';

import { downloadDataFrameAsCsv } from '../inspector/utils/download';

import { LOG_LINE_BODY_FIELD_NAME } from './components/fieldSelector/logFields';
import { createLogRow } from './components/mocks/logRow';
import { logSeriesToLogsModel } from './logsModel';
import {
  calculateLogsLabelStats,
  calculateStats,
  checkLogsError,
  escapeUnescapedString,
  createLogRowsMap,
  getLogLevel,
  getLogLevelFromKey,
  getLogsExtractFields,
  getLogsVolumeMaximumRange,
  getLogsPermalinkRange,
  isMissingStringField,
  isMissingTimeField,
  logRowsToReadableJson,
  mergeLogsVolumeDataFrames,
  sortLogsResult,
  checkLogsSampled,
  checkLogsFromTimeMachine,
  downloadLogs,
  DownloadFormat,
} from './utils';

const mockGetBooleanValue = jest.fn((key: string, defaultValue: boolean) => defaultValue);

jest.mock('@grafana/runtime/internal', () => {
  const actual = jest.requireActual('@grafana/runtime/internal');
  return {
    ...actual,
    getFeatureFlagClient: jest.fn(() => ({
      getBooleanValue: mockGetBooleanValue,
    })),
  };
});

jest.mock('file-saver', () => jest.fn());

jest.mock('../inspector/utils/download', () => ({
  ...jest.requireActual('../inspector/utils/download'),
  downloadDataFrameAsCsv: jest.fn(),
}));

describe('deprecated getLoglevel()', () => {
  describe('with grafana.logLevelInference enabled', () => {
    beforeEach(() => {
      mockGetBooleanValue.mockImplementation((key, def) => (key === FlagKeys.GrafanaLogLevelInference ? true : def));
    });

    afterEach(() => {
      mockGetBooleanValue.mockImplementation((key, def) => def);
    });

    it('returns no log level on empty line', () => {
      expect(getLogLevel('')).toBe(LogLevel.unspecified);
    });

    it('returns no log level on when level is part of a word', () => {
      expect(getLogLevel('who warns us')).toBe(LogLevel.unspecified);
    });

    it('returns same log level for long and short version', () => {
      expect(getLogLevel('[Warn]')).toBe(LogLevel.warning);
      expect(getLogLevel('[Warning]')).toBe(LogLevel.warning);
      expect(getLogLevel('[Warn]')).toBe('warning');
    });

    it('returns correct log level when level is capitalized', () => {
      expect(getLogLevel('WARN')).toBe(LogLevel.warn);
    });

    it('returns log level on line contains a log level', () => {
      expect(getLogLevel('warn: it is looking bad')).toBe(LogLevel.warn);
      expect(getLogLevel('2007-12-12 12:12:12 [WARN]: it is looking bad')).toBe(LogLevel.warn);
    });

    it('returns first log level found', () => {
      expect(getLogLevel('WARN this could be a debug message')).toBe(LogLevel.warn);
      expect(getLogLevel('WARN this is a non-critical message')).toBe(LogLevel.warn);
    });

    it('returns unspecified (not unknown) when no level is present in the line', () => {
      const level = getLogLevel('a line without any level word');
      expect(level).toBe(LogLevel.unspecified);
      expect(level).toBe('');
      expect(level).not.toBe(LogLevel.unknown);
    });

    it('returns the actual unknown level when the line explicitly contains it', () => {
      const level = getLogLevel('2007-12-12 12:12:12 [unknown]: something happened');
      expect(level).toBe(LogLevel.unknown);
      expect(level).toBe('unknown');
      expect(level).not.toBe(LogLevel.unspecified);
    });
  });

  describe('with grafana.logLevelInference disabled', () => {
    it('returns unspecified (not unknown) regardless of the line content', () => {
      const level = getLogLevel('error warn info');
      expect(level).toBe(LogLevel.unspecified);
      expect(level).toBe('');
      expect(level).not.toBe(LogLevel.unknown);
    });
  });
});

describe('getLogLevelFromKey()', () => {
  it('returns correct log level', () => {
    expect(getLogLevelFromKey('info')).toBe(LogLevel.info);
  });
  it('returns correct log level when level is capitalized', () => {
    expect(getLogLevelFromKey('INFO')).toBe(LogLevel.info);
  });
  describe('Numeric log levels', () => {
    it('returns critical', () => {
      expect(getLogLevelFromKey(0)).toBe(LogLevel.critical);
      expect(getLogLevelFromKey('0')).toBe(LogLevel.critical);
      expect(getLogLevelFromKey('1')).toBe(LogLevel.critical);
      expect(getLogLevelFromKey('2')).toBe(LogLevel.critical);
    });
    it('returns error', () => {
      expect(getLogLevelFromKey('3')).toBe(LogLevel.error);
    });
    it('returns warning', () => {
      expect(getLogLevelFromKey('4')).toBe(LogLevel.warning);
    });
    it('returns info', () => {
      expect(getLogLevelFromKey('5')).toBe(LogLevel.info);
      expect(getLogLevelFromKey('6')).toBe(LogLevel.info);
    });
    it('returns debug', () => {
      expect(getLogLevelFromKey('7')).toBe(LogLevel.debug);
    });
    it('returns unspecified log level when level is an unexpected integer', () => {
      expect(getLogLevelFromKey('8')).toBe(LogLevel.unspecified);
      expect(getLogLevelFromKey(8)).toBe(LogLevel.unspecified);
    });
  });

  describe('unspecified vs unknown', () => {
    it('returns the actual unknown level when the key is explicitly "unknown"', () => {
      const level = getLogLevelFromKey('unknown');
      expect(level).toBe(LogLevel.unknown);
      expect(level).toBe('unknown');
      expect(level).not.toBe(LogLevel.unspecified);
    });

    it('returns unspecified (not unknown) for an empty key', () => {
      const level = getLogLevelFromKey('');
      expect(level).toBe(LogLevel.unspecified);
      expect(level).toBe('');
      expect(level).not.toBe(LogLevel.unknown);
    });

    it('returns unspecified (not unknown) for an unrecognized key', () => {
      const level = getLogLevelFromKey('not-a-level');
      expect(level).toBe(LogLevel.unspecified);
      expect(level).toBe('');
      expect(level).not.toBe(LogLevel.unknown);
    });
  });
});

describe('calculateLogsLabelStats()', () => {
  test('should return no stats for empty rows', () => {
    expect(calculateLogsLabelStats([], '')).toEqual([]);
  });

  test('should return no stats of label is not found', () => {
    const rows = [
      {
        entry: 'foo 1',
        labels: {
          foo: 'bar',
        } as Labels,
      },
    ] as LogRowModel[];

    expect(calculateLogsLabelStats(rows, 'baz')).toEqual([]);
  });

  test('should return stats for found labels', () => {
    const rows = [
      {
        entry: 'foo 1',
        labels: {
          foo: 'bar',
        } as Labels,
      },
      {
        entry: 'foo 0',
        labels: {
          foo: 'xxx',
        } as Labels,
      },
      {
        entry: 'foo 2',
        labels: {
          foo: 'bar',
        } as Labels,
      },
    ] as LogRowModel[];

    expect(calculateLogsLabelStats(rows, 'foo')).toMatchObject([
      {
        value: 'bar',
        count: 2,
      },
      {
        value: 'xxx',
        count: 1,
      },
    ]);
  });
});

describe('calculateStats()', () => {
  test('should return no stats for empty array', () => {
    expect(calculateStats([])).toEqual([]);
  });

  test('should return correct stats', () => {
    const values = ['one', 'one', null, undefined, 'two'];
    expect(calculateStats(values)).toMatchObject([
      {
        value: 'one',
        count: 2,
        proportion: 2 / 3,
      },
      {
        value: 'two',
        count: 1,
        proportion: 1 / 3,
      },
    ]);
  });
});

describe('sortLogsResult', () => {
  const firstRow: LogRowModel = {
    rowIndex: 0,
    entryFieldIndex: 0,
    dataFrame: new MutableDataFrame(),
    entry: '',
    hasAnsi: false,
    hasUnescapedContent: false,
    labels: {},
    logLevel: LogLevel.info,
    raw: '',
    timeEpochMs: 0,
    timeEpochNs: '0',
    timeFromNow: '',
    timeLocal: '',
    timeUtc: '',
    uid: '1',
  };
  const sameAsFirstRow = firstRow;
  const secondRow: LogRowModel = {
    rowIndex: 1,
    entryFieldIndex: 0,
    dataFrame: new MutableDataFrame(),
    entry: '',
    hasAnsi: false,
    hasUnescapedContent: false,
    labels: {},
    logLevel: LogLevel.info,
    raw: '',
    timeEpochMs: 10,
    timeEpochNs: '10000000',
    timeFromNow: '',
    timeLocal: '',
    timeUtc: '',
    uid: '2',
  };

  describe('when called with LogsSortOrder.Descending', () => {
    it('then it should sort descending', () => {
      const logsResult: LogsModel = {
        rows: [firstRow, sameAsFirstRow, secondRow],
        hasUniqueLabels: false,
      };
      const result = sortLogsResult(logsResult, LogsSortOrder.Descending);

      expect(result).toEqual({
        rows: [secondRow, firstRow, sameAsFirstRow],
        hasUniqueLabels: false,
      });
    });
  });

  describe('when called with LogsSortOrder.Ascending', () => {
    it('then it should sort ascending', () => {
      const logsResult: LogsModel = {
        rows: [secondRow, firstRow, sameAsFirstRow],
        hasUniqueLabels: false,
      };
      const result = sortLogsResult(logsResult, LogsSortOrder.Ascending);

      expect(result).toEqual({
        rows: [firstRow, sameAsFirstRow, secondRow],
        hasUniqueLabels: false,
      });
    });
  });
});

describe('checkLogsError()', () => {
  const log = {
    labels: {
      __error__: 'Error Message',
      foo: 'boo',
    } as Labels,
  } as LogRowModel;
  test('should return the error if present', () => {
    expect(checkLogsError(log)).toStrictEqual('Error Message');
  });
  test('should return undefined otherwise', () => {
    expect(checkLogsError({ ...log, labels: {} })).toStrictEqual(undefined);
  });
});

describe('checkLogsSampled()', () => {
  const log = {
    labels: {
      __adaptive_logs_sampled__: 'true',
      foo: 'boo',
    } as Labels,
  } as LogRowModel;
  test('should return a message if is sampled', () => {
    expect(checkLogsSampled(log)).toStrictEqual('Logs like this one have been dropped by Adaptive Logs');
  });
  test('should return an interpolated message if is sampled', () => {
    expect(
      checkLogsSampled({
        ...log,
        labels: {
          __adaptive_logs_sampled__: '10',
        },
      })
    ).toStrictEqual('10% of logs like this one have been dropped by Adaptive Logs');
  });
  test('should return undefined otherwise', () => {
    expect(checkLogsSampled({ ...log, labels: {} })).toStrictEqual(undefined);
  });
});

describe('checkLogsFromTimeMachine()', () => {
  const log = {
    labels: {
      __time_machine__: 'true',
      foo: 'boo',
    } as Labels,
  } as LogRowModel;
  test('should return a message if retrieved from Time Machine', () => {
    expect(checkLogsFromTimeMachine(log)).toStrictEqual(
      'This log line was dropped by Adaptive Logs but remains available for a limited time'
    );
  });
  test('should return undefined otherwise', () => {
    expect(checkLogsFromTimeMachine({ ...log, labels: {} })).toStrictEqual(undefined);
  });
});

describe('logRowsToReadableJson', () => {
  const testRow: LogRowModel = {
    rowIndex: 0,
    entryFieldIndex: 1,
    dataFrame: {
      length: 1,
      fields: [
        {
          name: 'timestamp',
          type: FieldType.time,
          config: {},
          values: [1],
        },
        {
          name: 'body',
          type: FieldType.string,
          config: {},
          values: ['test entry'],
        },
      ],
    },
    entry: 'test entry',
    hasAnsi: false,
    hasUnescapedContent: false,
    labels: {
      foo: 'bar',
    },
    logLevel: LogLevel.info,
    raw: '',
    timeEpochMs: 10,
    timeEpochNs: '123456789',
    timeFromNow: '',
    timeLocal: '',
    timeUtc: '',
    uid: '2',
  };
  const testDf: DataFrame = {
    length: 1,
    fields: [
      {
        name: 'timestamp',
        type: FieldType.time,
        config: {},
        values: [1],
      },
      {
        name: 'body',
        type: FieldType.string,
        config: {},
        values: ['test entry'],
      },
      {
        name: 'foo2',
        type: FieldType.string,
        config: {},
        values: ['bar2'],
      },
    ],
  };
  const testRow2: LogRowModel = {
    rowIndex: 0,
    entryFieldIndex: 1,
    dataFrame: testDf,
    entry: 'test entry',
    hasAnsi: false,
    hasUnescapedContent: false,
    labels: {
      foo: 'bar',
    },
    logLevel: LogLevel.info,
    raw: '',
    timeEpochMs: 10,
    timeEpochNs: '123456789',
    timeFromNow: '',
    timeLocal: '',
    timeUtc: '',
    uid: '2',
  };

  it('should format a single row', () => {
    const result = logRowsToReadableJson([testRow]);

    expect(result).toEqual([
      { date: '1970-01-01T00:00:00.010Z', line: 'test entry', timestamp: '123456789', fields: { foo: 'bar' } },
    ]);
  });

  it('should format a df field row', () => {
    const result = logRowsToReadableJson([testRow2]);

    expect(result).toEqual([
      {
        date: '1970-01-01T00:00:00.010Z',
        line: 'test entry',
        timestamp: '123456789',
        fields: { foo: 'bar', foo2: 'bar2' },
      },
    ]);
  });
});

describe('mergeLogsVolumeDataFrames', () => {
  function mockLogVolume(level: string, timestamps: number[], values: number[]): DataFrame {
    const frame = new MutableDataFrame();
    frame.addField({ name: 'Time', type: FieldType.time, values: timestamps });
    frame.addField({ name: 'Value', type: FieldType.number, values, config: { displayNameFromDS: level } });
    return frame;
  }

  it('merges log volumes', () => {
    // timestamps: 1 2 3 4 5 6

    // info 1:     1 - 1 - - -
    // info 2:     2 3 - - - -
    // total:      3 3 1 - - -
    const infoVolume1 = mockLogVolume('info', [1, 3], [1, 1]);
    const infoVolume2 = mockLogVolume('info', [1, 2], [2, 3]);

    // debug 1:    - 2 3 - - -
    // debug 2:    1 - - - 0 -
    // total:      1 2 3 - 0 -
    const debugVolume1 = mockLogVolume('debug', [2, 3], [2, 3]);
    const debugVolume2 = mockLogVolume('debug', [1, 5], [1, 0]);

    // error 1:    1 - - - - 1
    // error 2:    1 - - - - -
    // total:      2 - - - - 1
    const errorVolume1 = mockLogVolume('error', [1, 6], [1, 1]);
    const errorVolume2 = mockLogVolume('error', [1], [1]);

    // all totals: 6 5 4 - 0 2

    const { dataFrames: merged, maximum } = mergeLogsVolumeDataFrames([
      infoVolume1,
      infoVolume2,
      debugVolume1,
      debugVolume2,
      errorVolume1,
      errorVolume2,
    ]);

    expect(merged).toHaveLength(3);
    expect(merged).toMatchObject([
      {
        fields: [
          {
            name: 'Time',
            type: FieldType.time,
            values: [1, 2, 3],
          },
          {
            name: 'Value',
            type: FieldType.number,
            values: [3, 3, 1],
            config: {
              displayNameFromDS: 'info',
            },
          },
        ],
      },
      {
        fields: [
          {
            name: 'Time',
            type: FieldType.time,
            values: [1, 2, 3, 5],
          },
          {
            name: 'Value',
            type: FieldType.number,
            values: [1, 2, 3, 0],
            config: {
              displayNameFromDS: 'debug',
            },
          },
        ],
      },
      {
        fields: [
          {
            name: 'Time',
            type: FieldType.time,
            values: [1, 6],
          },
          {
            name: 'Value',
            type: FieldType.number,
            values: [2, 1],
            config: {
              displayNameFromDS: 'error',
            },
          },
        ],
      },
    ]);
    expect(maximum).toBe(6);
  });

  it('produces merged results order by time', () => {
    const frame1 = mockLogVolume('info', [1600000000001, 1600000000009], [1, 1]);
    const frame2 = mockLogVolume('info', [1600000000000, 1600000000005], [1, 1]);

    const { dataFrames: merged } = mergeLogsVolumeDataFrames([frame1, frame2]);

    expect(merged).toMatchObject([
      {
        fields: [
          {
            name: 'Time',
            type: FieldType.time,
            values: [1600000000000, 1600000000001, 1600000000005, 1600000000009],
          },
          {
            name: 'Value',
            type: FieldType.number,
            values: [1, 1, 1, 1],
            config: {
              displayNameFromDS: 'info',
            },
          },
        ],
      },
    ]);
  });
});

describe('getLogsVolumeDimensions', () => {
  function mockLogVolumeDataFrame(values: number[], absoluteRange: AbsoluteTimeRange) {
    return new MutableDataFrame({
      meta: {
        custom: {
          absoluteRange,
        },
      },
      fields: [
        {
          name: 'time',
          type: FieldType.time,
          values: [],
        },
        {
          name: 'value',
          type: FieldType.number,
          values: values,
        },
      ],
    });
  }

  it('calculates the maximum value and range of all log volumes', () => {
    const maximumRange = getLogsVolumeMaximumRange([
      mockLogVolumeDataFrame([], { from: 5, to: 20 }),
      mockLogVolumeDataFrame([], { from: 10, to: 25 }),
      mockLogVolumeDataFrame([], { from: 7, to: 23 }),
    ]);

    expect(maximumRange).toEqual({ from: 5, to: 25 });
  });
});

describe('escapeUnescapedString', () => {
  it('does not modify strings without unescaped characters', () => {
    expect(escapeUnescapedString('a simple string')).toBe('a simple string');
  });
  it('escapes unescaped strings', () => {
    expect(escapeUnescapedString(`\\r\\n|\\n|\\t|\\r`)).toBe(`\n|\n|\t|\n`);
  });
});

describe('findMatchingRow', () => {
  function setup(frames: DataFrame[]) {
    const logsModel = logSeriesToLogsModel(frames);
    const rows = logsModel?.rows || [];
    const findMatchingRow = createLogRowsMap();
    for (const row of rows) {
      expect(findMatchingRow(row)).toBeFalsy();
    }
    return { rows, findMatchingRow };
  }

  it('ignores rows from different queries', () => {
    const { logFrameA, logFrameB } = getMockFrames();
    logFrameA.refId = 'A';
    logFrameB.refId = 'B';
    const { rows, findMatchingRow } = setup([logFrameA, logFrameB]);

    for (const row of rows) {
      const targetRow = { ...row, dataFrame: { ...logFrameA, refId: 'Z' } };
      expect(findMatchingRow(targetRow)).toBeFalsy();
    }
  });

  it('matches rows by rowId', () => {
    const { logFrameA, logFrameB } = getMockFrames();
    const { rows, findMatchingRow } = setup([logFrameA, logFrameB]);

    for (const row of rows) {
      const targetRow = { ...row, entry: `${Math.random()}`, timeEpochNs: `${Math.ceil(Math.random() * 1000000)}` };
      expect(findMatchingRow(targetRow)).toBeTruthy();
    }
  });

  it('matches rows by entry and nanosecond time', () => {
    const { logFrameA, logFrameB } = getMockFrames();
    logFrameA.fields[4].values = [];
    logFrameB.fields[4].values = [];
    const { rows, findMatchingRow } = setup([logFrameA, logFrameB]);

    for (const row of rows) {
      const targetRow = { ...row, rowId: undefined };
      expect(findMatchingRow(targetRow)).toBeTruthy();
    }
  });
});

describe('downloadLogs', () => {
  const logs = [
    createLogRow({ timeEpochMs: 100, entry: 'test entry', labels: { label: 'value', otherLabel: 'other value' } }),
  ];
  describe('Text format', () => {
    beforeEach(() => {
      jest.mocked(saveAs).mockClear();
    });

    it('Downloads logs in txt format', async () => {
      downloadLogs(DownloadFormat.Text, logs);

      const blob = jest.mocked(saveAs).mock.calls[0][0];
      const text = typeof blob === 'string' ? blob : await blob.text();

      expect(text).toContain('test entry');
    });

    it('Downloads selected fields in txt format', async () => {
      downloadLogs(DownloadFormat.Text, logs, [], ['label', 'otherLabel']);

      const blob = jest.mocked(saveAs).mock.calls[0][0];
      const text = typeof blob === 'string' ? blob : await blob.text();

      expect(text).toContain('value other value');
    });

    it('Downloads selected fields including log line', async () => {
      downloadLogs(DownloadFormat.Text, logs, [], ['label', LOG_LINE_BODY_FIELD_NAME]);

      const blob = jest.mocked(saveAs).mock.calls[0][0];
      const text = typeof blob === 'string' ? blob : await blob.text();

      expect(text).toContain('test entry');
    });

    it('Downloads selected fields that come from data frame fields instead of labels', async () => {
      // Shaped like an Elasticsearch logs response with `_source` as the log message field
      const frame = toDataFrame({
        refId: 'A',
        meta: { preferredVisualisationType: 'logs' },
        fields: [
          { name: '@timestamp', type: FieldType.time, values: [100] },
          { name: '_source', type: FieldType.string, values: ['{"host":"a","message":"disk full"}'] },
          { name: '_id', type: FieldType.string, values: ['abc'] },
          { name: 'host', type: FieldType.string, values: ['a'] },
          { name: 'id', type: FieldType.string, values: ['logs#abc'] },
          { name: 'message', type: FieldType.string, values: ['disk full'] },
        ],
      });
      const rows = logSeriesToLogsModel([frame])!.rows;
      expect(rows[0].labels.message).toBeUndefined();

      downloadLogs(DownloadFormat.Text, rows, [], ['host', 'message']);

      const blob = jest.mocked(saveAs).mock.calls[0][0];
      const text = typeof blob === 'string' ? blob : await blob.text();

      expect(text).toMatch(/\ta disk full\n$/);
    });
  });

  describe('JSON format', () => {
    beforeEach(() => {
      jest.mocked(saveAs).mockClear();
    });

    it('Downloads logs in JSON format', async () => {
      downloadLogs(DownloadFormat.Json, logs);

      const blob = jest.mocked(saveAs).mock.calls[0][0];
      const text = typeof blob === 'string' ? blob : await blob.text();

      expect(JSON.parse(text)[0]).toEqual(
        expect.objectContaining({
          line: 'test entry',
          fields: { label: 'value', otherLabel: 'other value' },
        })
      );
    });

    it('Downloads selected fields in JSON format', async () => {
      downloadLogs(DownloadFormat.Json, logs, [], ['otherLabel']);

      const blob = jest.mocked(saveAs).mock.calls[0][0];
      const text = typeof blob === 'string' ? blob : await blob.text();

      expect(JSON.parse(text)[0]).toEqual(
        expect.objectContaining({
          line: 'test entry',
          fields: { otherLabel: 'other value' },
        })
      );
    });
  });

  describe('CSV format', () => {
    beforeAll(() => {
      mockTransformationsRegistry([extractFieldsTransformer, organizeFieldsTransformer, filterFieldsByNameTransformer]);
    });

    beforeEach(() => {
      jest.mocked(downloadDataFrameAsCsv).mockClear();
    });

    it('includes the log line when log line body field is selected', async () => {
      const csvLogs = [
        createLogRow({
          timeEpochMs: 100,
          entry: 'test entry',
          labels: { label: 'value' },
          dataFrame: toDataFrame({
            refId: 'A',
            fields: [
              { name: 'Time', type: FieldType.time, values: [100] },
              { name: 'Line', type: FieldType.string, values: ['test entry'] },
              { name: 'labels', type: FieldType.other, values: [{ label: 'value' }] },
            ],
          }),
          rowIndex: 0,
        }),
      ];

      await downloadLogs(DownloadFormat.CSV, csvLogs, [], [LOG_LINE_BODY_FIELD_NAME]);

      expect(downloadDataFrameAsCsv).toHaveBeenCalledTimes(1);
      const exportedFrame = jest.mocked(downloadDataFrameAsCsv).mock.calls[0][0];
      const lineField = exportedFrame.fields.find((f) => f.name === 'Line');
      expect(lineField).toBeDefined();
      expect(lineField?.values).toContain('test entry');
    });

    it('includes the data plane log line when log line body field is selected', async () => {
      const csvLogs = [
        createLogRow({
          timeEpochMs: 100,
          entry: 'test entry',
          labels: { label: 'value' },
          dataFrame: toDataFrame({
            refId: 'A',
            fields: [
              { name: 'timestamp', type: FieldType.time, values: [100] },
              { name: 'body', type: FieldType.string, values: ['test entry'] },
              { name: 'labels', type: FieldType.other, values: [{ label: 'value' }] },
            ],
            meta: {
              type: DataFrameType.LogLines,
            },
          }),
          rowIndex: 0,
        }),
      ];

      await downloadLogs(DownloadFormat.CSV, csvLogs, [], [LOG_LINE_BODY_FIELD_NAME]);

      expect(downloadDataFrameAsCsv).toHaveBeenCalledTimes(1);
      const exportedFrame = jest.mocked(downloadDataFrameAsCsv).mock.calls[0][0];
      const lineField = exportedFrame.fields.find((f) => f.name === 'body');
      expect(lineField).toBeDefined();
      expect(lineField?.values).toContain('test entry');
    });
  });
});

describe('isMissingTimeField', () => {
  it('returns false when series is undefined', () => {
    expect(isMissingTimeField(undefined)).toBe(false);
  });

  it('returns false when series is empty', () => {
    expect(isMissingTimeField([])).toBe(false);
  });

  it('returns false when frames have rows and a time field', () => {
    const frame = toDataFrame({
      fields: [
        { name: 'timestamp', type: FieldType.time, values: [1, 2] },
        { name: 'message', type: FieldType.string, values: ['a', 'b'] },
      ],
    });
    expect(isMissingTimeField([frame])).toBe(false);
  });

  it('returns false when frames are empty (no rows) even without a time field', () => {
    const frame = toDataFrame({
      fields: [{ name: 'message', type: FieldType.string, values: [] }],
    });
    expect(isMissingTimeField([frame])).toBe(false);
  });

  it('returns true when frames have rows but no time field', () => {
    const frame = toDataFrame({
      fields: [{ name: 'message', type: FieldType.string, values: ['a', 'b'] }],
    });
    expect(isMissingTimeField([frame])).toBe(true);
  });

  it('returns true when only a number field is present (no time, no string)', () => {
    const frame = toDataFrame({
      fields: [{ name: 'count', type: FieldType.number, values: [1, 2] }],
    });
    expect(isMissingTimeField([frame])).toBe(true);
  });

  it('returns false if any frame has a time field', () => {
    const frameWithTime = toDataFrame({
      fields: [
        { name: 'timestamp', type: FieldType.time, values: [1] },
        { name: 'message', type: FieldType.string, values: ['a'] },
      ],
    });
    const frameWithoutTime = toDataFrame({
      fields: [{ name: 'message', type: FieldType.string, values: ['b'] }],
    });
    expect(isMissingTimeField([frameWithTime, frameWithoutTime])).toBe(false);
  });
});

describe('isMissingStringField', () => {
  it('returns false when series is undefined', () => {
    expect(isMissingStringField(undefined)).toBe(false);
  });

  it('returns false when series is empty', () => {
    expect(isMissingStringField([])).toBe(false);
  });

  it('returns false when frames have rows and a string field', () => {
    const frame = toDataFrame({
      fields: [
        { name: 'timestamp', type: FieldType.time, values: [1, 2] },
        { name: 'message', type: FieldType.string, values: ['a', 'b'] },
      ],
    });
    expect(isMissingStringField([frame])).toBe(false);
  });

  it('returns false when frames are empty (no rows) even without a string field', () => {
    const frame = toDataFrame({
      fields: [{ name: 'timestamp', type: FieldType.time, values: [] }],
    });
    expect(isMissingStringField([frame])).toBe(false);
  });

  it('returns true when frames have rows but no string field', () => {
    const frame = toDataFrame({
      fields: [{ name: 'timestamp', type: FieldType.time, values: [1, 2] }],
    });
    expect(isMissingStringField([frame])).toBe(true);
  });
});

describe('getLogsPermalinkRange', () => {
  let row: LogRowModel, rows: LogRowModel[];
  beforeEach(() => {
    row = createLogRow({
      uid: 'row',
      timeEpochMs: 1111112222222,
    });
    rows = [
      createLogRow({
        uid: 'previous',
        timeEpochMs: 1111113333333,
      }),
      row,
    ];
  });

  describe('when sorting by oldest first', () => {
    const range = {
      from: 1111111111111,
      to: 1111114444444,
    };

    it('starts the range at the previous log line', () => {
      const older = createLogRow({ uid: 'older', timeEpochMs: 1111111555555 });
      // The rows are not necessarily in display order
      const rows = [row, createLogRow({ uid: 'newer', timeEpochMs: 1111113333333 }), older];

      expect(getLogsPermalinkRange({ ...row }, rows, range, LogsSortOrder.Ascending)).toEqual({
        from: '2005-03-18T02:05:55.555Z',
        to: '2005-03-18T02:54:04.444Z',
      });
    });

    it('keeps the range start when there is no previous log line', () => {
      expect(getLogsPermalinkRange(row, [row], range, LogsSortOrder.Ascending)).toEqual({
        from: '2005-03-18T01:58:31.111Z',
        to: '2005-03-18T02:54:04.444Z',
      });
    });

    it('extends the range end when the log line is after the range', () => {
      const late = createLogRow({ uid: 'late', timeEpochMs: 1111115555555 });

      // `rows` holds a log line before it, so the range start is that one's
      expect(getLogsPermalinkRange(late, [...rows, late], range, LogsSortOrder.Ascending)).toEqual({
        from: '2005-03-18T02:35:33.333Z',
        to: '2005-03-18T03:12:35.556Z',
      });
    });

    it('slides the range start when the log line is before the range and there is no previous log line', () => {
      expect(
        getLogsPermalinkRange(row, [row], { from: 1111112222223, to: 1111114444444 }, LogsSortOrder.Ascending)
      ).toEqual({
        from: '2005-03-18T02:17:02.221Z',
        to: '2005-03-18T02:54:04.444Z',
      });
    });
  });

  it('finds the previous log line when the row is a copy of the one in the list', () => {
    const range = {
      from: 1111111111111,
      to: 1111114444444,
    };
    expect(getLogsPermalinkRange({ ...row }, rows, range)).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:35:33.333Z',
    });
  });

  it('returns the range relative to the previous log line', () => {
    const range = {
      from: 1111111111111,
      to: 1111114444444,
    };
    expect(getLogsPermalinkRange(row, rows, range)).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:35:33.333Z',
    });
  });

  it('returns the range relative to the previous log line', () => {
    const range = {
      from: 1111111111110,
      to: 1111111111111,
    };
    expect(getLogsPermalinkRange(row, [row], range)).toEqual({
      from: '2005-03-18T01:58:31.110Z',
      to: '2005-03-18T02:17:02.223Z',
    });
  });
  it('ignores previous logs belonging to another query', () => {
    const otherQueryLog = createLogRow({
      timeEpochMs: 1111114444444,
      dataFrame: toDataFrame({ refId: 'B', fields: [] }),
    });
    expect(
      getLogsPermalinkRange(row, [rows[0], otherQueryLog, row], {
        from: 1111111111111,
        to: 1111115555555,
      })
    ).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:35:33.333Z',
    });
  });

  it('skips previous logs with the same timestamp', () => {
    const sameTimeLog = createLogRow({ timeEpochMs: row.timeEpochMs });
    expect(
      getLogsPermalinkRange(row, [rows[0], sameTimeLog, row], {
        from: 1111111111111,
        to: 1111114444444,
      })
    ).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:35:33.333Z',
    });
  });

  it('keeps the requested end when there is no later sibling and the log is within range', () => {
    expect(
      getLogsPermalinkRange(row, [row], {
        from: 1111111111111,
        to: 1111114444444,
      })
    ).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:54:04.444Z',
    });
  });
});

describe('getLogsExtractFields', () => {
  it.each([
    {
      name: 'legacy Loki labels',
      meta: undefined,
      fieldName: 'labels',
      fieldType: FieldType.other,
      typeInfo: { frame: 'json.RawMessage' },
      extract: true,
    },
    {
      name: 'dataplane labels',
      meta: { type: DataFrameType.LogLines },
      fieldName: 'labels',
      fieldType: FieldType.other,
      typeInfo: undefined,
      extract: true,
    },
    {
      name: 'ordinary object fields',
      meta: undefined,
      fieldName: 'attributes',
      fieldType: FieldType.other,
      typeInfo: { frame: 'json.RawMessage' },
      extract: false,
    },
    {
      name: 'string labels',
      meta: { type: DataFrameType.LogLines },
      fieldName: 'labels',
      fieldType: FieldType.string,
      typeInfo: undefined,
      extract: false,
    },
  ])('selects extraction transforms for $name', ({ meta, fieldName, fieldType, typeInfo, extract }) => {
    const frame = toDataFrame({ fields: [{ name: fieldName, type: fieldType, values: [], typeInfo }], meta });
    expect(getLogsExtractFields(frame)).toEqual(
      extract
        ? [
            {
              id: 'extractFields',
              options: { format: 'json', keepTime: false, replace: false, source: 'labels' },
            },
          ]
        : []
    );
  });
});
