import { renderHook } from '@testing-library/react';
import { render, screen } from 'test/test-utils';

import { FieldType, toDataFrame } from '@grafana/data';
import { mockComboboxRect } from '@grafana/test-utils';
import { useDimensionFieldOptions } from 'app/features/dimensions/editors/ScaleDimensionEditor';

import { defaultStyleConfig } from '../style/types';

import { StyleEditor } from './StyleEditor';

describe('StyleEditor size field options', () => {
  beforeEach(() => mockComboboxRect());

  function renderEditor(sizeFieldType?: FieldType, field?: string, collision = false) {
    const frame = toDataFrame({
      fields: [
        { name: 'Population', type: FieldType.number, values: [42] },
        { name: 'City', type: FieldType.string, values: ['Oslo'] },
        ...(collision ? [{ name: 'Count', config: { displayName: 'City' }, type: FieldType.number, values: [1] }] : []),
      ],
    });
    const { user } = render(
      <StyleEditor
        value={{ ...defaultStyleConfig, size: { ...defaultStyleConfig.size, field } }}
        context={{ data: [frame] }}
        item={{ settings: { hideSymbol: true, sizeFieldType } }}
        onChange={jest.fn()}
      />
    );

    return user;
  }

  async function openSizeOptions(sizeFieldType?: FieldType) {
    const user = renderEditor(sizeFieldType);
    await user.click(screen.getByRole('combobox', { name: 'Size' }));
    expect(await screen.findByRole('option', { name: 'Population' })).toBeInTheDocument();
  }

  it('offers only numeric fields when the marker size filter is set', async () => {
    await openSizeOptions(FieldType.number);
    expect(screen.queryByRole('option', { name: 'City' })).not.toBeInTheDocument();
  });

  it('displays a saved string size field without offering it for selection', async () => {
    const user = renderEditor(FieldType.number, 'City');
    const size = screen.getByRole('combobox', { name: 'Size' });
    expect(size).toHaveValue('City');
    expect(screen.queryByText('Min')).not.toBeInTheDocument();
    expect(screen.queryByText('Max')).not.toBeInTheDocument();
    await user.click(size);
    expect(await screen.findByRole('option', { name: 'Population' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'City' })).not.toBeInTheDocument();
  });

  it('uses the first raw match when a later numeric display name collides', async () => {
    const user = renderEditor(FieldType.number, 'City', true);
    expect(screen.queryByText('Min')).not.toBeInTheDocument();
    await user.click(screen.getByRole('combobox', { name: 'Size' }));
    expect(await screen.findByRole('option', { name: 'Population' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /City/ })).not.toBeInTheDocument();
  });

  it('keeps string fields available for layers without a size filter', async () => {
    await openSizeOptions();
    expect(screen.getByRole('option', { name: 'City' })).toBeInTheDocument();
  });
});

describe('numeric dimension options', () => {
  it.each([true, false])('resolves a shared alias in frame order with numeric first=%s', (first) => {
    const fields = [
      { name: 'City', type: FieldType.number, values: [42] },
      { name: 'Label', config: { displayName: 'City' }, type: FieldType.string, values: ['Oslo'] },
    ];
    const frames = [
      toDataFrame({ name: 'A', fields: first ? fields : fields.reverse() }),
      toDataFrame({ name: 'B', fields: [{ name: 'Other', type: FieldType.string, values: ['x'] }] }),
    ];
    const { result } = renderHook(() =>
      useDimensionFieldOptions(frames, undefined, { label: 'Fixed', value: 'fixed' }, FieldType.number)
    );
    expect(result.current.selectOptions.filter(({ value }) => value === 'City')).toHaveLength(first ? 1 : 0);
  });
});
