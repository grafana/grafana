import { act, renderHook } from '@testing-library/react';

import {
  type DataFrame,
  type DataTransformerConfig,
  type Field,
  FieldType,
  getFieldDisplayName,
  toDataFrame,
} from '@grafana/data';
import { getPanelPlugin } from '@grafana/data/test';
import { setPluginImportUtils } from '@grafana/runtime';
import { VizPanel } from '@grafana/scenes';

import { InternalFieldsProvider, omitInternalFields, useTransformationEditorInput } from './internalFields';

const logsTable = getPanelPlugin({ id: 'logs-table' }).setInternalFields(({ name }) => ['id', 'labels'].includes(name));
const table = getPanelPlugin({ id: 'table' });
const getPlugin = (id: string) => (id === 'logs-table' ? logsTable : table);

setPluginImportUtils({
  importPanelPlugin: (id) => Promise.resolve(getPlugin(id)),
  getPanelPluginFromCache: getPlugin,
});

const createLogs = (labelsConfig: Field['config'] = {}) => [
  toDataFrame({
    fields: [
      { name: 'labels', type: FieldType.other, values: [{ app: 'web' }], config: labelsConfig },
      { name: 'timestamp', type: FieldType.time, values: [1] },
      { name: 'body', type: FieldType.string, values: ['line'] },
      { name: 'id', type: FieldType.string, values: ['1_a'] },
    ],
  }),
];

const getNames = (frames: DataFrame[]) => frames.flatMap(({ fields }) => fields.map(({ name }) => name));

function setup(transformation: DataTransformerConfig, input = createLogs()) {
  const panel = new VizPanel({ pluginId: 'logs-table' });
  panel.activate();

  const view = renderHook((config: DataTransformerConfig) => useTransformationEditorInput(input, config), {
    initialProps: transformation,
    wrapper: ({ children }) => <InternalFieldsProvider panel={panel}>{children}</InternalFieldsProvider>,
  });

  return { ...view, input, panel };
}

describe('useTransformationEditorInput', () => {
  it.each([
    { desc: 'an organize that has no options yet', id: 'organize', options: {} },
    {
      desc: 'an organize whose order was saved with every field',
      id: 'organize',
      options: { indexByName: { labels: 0, body: 1, timestamp: 2, id: 3 }, excludeByName: { body: true } },
    },
    { desc: 'a sort on another field', id: 'sortBy', options: { sort: [{ field: 'body' }] } },
    {
      desc: 'a matcher, whose config has an id key',
      id: 'groupToNestedTable',
      options: { rules: [{ matcher: { id: 'byName', options: 'body' }, operation: 'groupby' }] },
    },
  ])('leaves internal fields out of $desc', ({ id, options }) => {
    const { result } = setup({ id, options });

    expect(getNames(result.current)).toEqual(['timestamp', 'body']);
  });

  it.each([
    { desc: 'filter by name, which saves the names it lists', id: 'filterFieldsByName', options: {} },
    { desc: 'extract fields, which reads labels', id: 'extractFields', options: {} },
    {
      desc: 'an organize that drops the fields it does not list',
      id: 'organize',
      options: { includeByName: { body: true } },
    },
    {
      desc: 'an organize that had an internal field excluded',
      id: 'organize',
      options: { excludeByName: { id: false } },
    },
    {
      desc: 'an organize that renames an internal field',
      id: 'organize',
      options: { renameByName: { labels: 'Tags' } },
    },
    {
      desc: 'a group by on an internal field',
      id: 'groupBy',
      options: { fields: { id: { aggregations: [], operation: 'groupby' } } },
    },
    { desc: 'a sort on an internal field', id: 'sortBy', options: { sort: [{ field: 'id' }] } },
  ])('keeps every field for $desc', ({ id, options }) => {
    const { result, input } = setup({ id, options });

    expect(result.current).toBe(input);
  });

  it('keeps every field when the options use the display name of an internal field', () => {
    const { result, input } = setup(
      { id: 'sortBy', options: { sort: [{ field: 'Tags' }] } },
      createLogs({ displayName: 'Tags' })
    );

    expect(result.current).toBe(input);
  });

  it('returns the same frames after an option changes, so editors do not reset', () => {
    const { result, rerender } = setup({ id: 'organize', options: {} });
    const first = result.current;

    rerender({ id: 'organize', options: { renameByName: { body: 'Line' } } });

    expect(getNames(first)).toEqual(['timestamp', 'body']);
    expect(result.current).toBe(first);
  });

  it('follows the visualization of the panel', async () => {
    const { result, input, panel } = setup({ id: 'organize', options: {} });
    expect(getNames(result.current)).toEqual(['timestamp', 'body']);

    await act(() => panel.changePluginType('table'));
    expect(result.current).toBe(input);

    await act(() => panel.changePluginType('logs-table'));
    expect(getNames(result.current)).toEqual(['timestamp', 'body']);
  });
});

describe('omitInternalFields', () => {
  it('keeps the display names that the fields have next to the internal ones', () => {
    const joined = toDataFrame({
      fields: [
        { name: 'id', type: FieldType.string, values: ['1_a'] },
        { name: 'id', type: FieldType.number, values: [7] },
      ],
    });

    const frames = omitInternalFields([joined], ({ type }) => type === FieldType.string);

    expect(frames[0].fields).toHaveLength(1);
    expect(getFieldDisplayName(frames[0].fields[0], frames[0], frames)).toBe('id 2');
  });
});
