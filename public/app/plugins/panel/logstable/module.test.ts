import { FieldType, PanelOptionsEditorBuilder, standardEditorsRegistry, toDataFrame } from '@grafana/data';
import { getAllOptionEditors } from 'app/core/components/OptionsUI/registry';

import { plugin } from './module';
import { type Options } from './options/types';

standardEditorsRegistry.setInit(getAllOptionEditors);

function buildItems() {
  const builder = new PanelOptionsEditorBuilder<Options>();
  plugin.getPanelOptionsSupplier()(builder, { data: [] });
  return builder.getItems();
}

describe('logs table module', () => {
  it('registers hover overflow as a disabled-by-default panel option', () => {
    const hoverOverflow = buildItems().find((item) => item.path === 'hoverOverflow');

    expect(hoverOverflow).toBeDefined();
    expect(hoverOverflow?.defaultValue).toBe(false);
  });

  it('declares the fields that only the panel needs as internal', () => {
    const frame = toDataFrame({
      fields: [
        { name: 'labels', type: FieldType.other, values: [{ app: 'web', __stream_shard__: '1' }] },
        { name: 'timestamp', type: FieldType.time, values: [1] },
        { name: 'body', type: FieldType.string, values: ['line'] },
        { name: 'id', type: FieldType.string, values: ['1_a'] },
        { name: 'labelTypes', type: FieldType.other, values: [{ app: 'I' }] },
        { name: 'app', type: FieldType.string, values: ['web'] },
        { name: '__stream_shard__', type: FieldType.string, values: ['1'] },
      ],
    });

    const internalFields = frame.fields.filter((field) => plugin.isInternalField?.(field, frame, [frame]));

    expect(internalFields.map(({ name }) => name)).toEqual(['labels', 'id', 'labelTypes', '__stream_shard__']);
  });
});
