import { render, screen } from '@testing-library/react';

import {
  ByNamesMatcherMode,
  FieldMatcherID,
  FieldType,
  fieldMatchers,
  toDataFrame,
  type ByNamesMatcherOptions,
} from '@grafana/data';

import { FieldNamesMatcherEditor } from './FieldNamesMatcherEditor';

const data = [
  toDataFrame({
    fields: [
      { name: 'A', type: FieldType.number, values: [1] },
      { name: 'B', type: FieldType.number, values: [2] },
    ],
  }),
];

function setup(options: ByNamesMatcherOptions) {
  return render(
    <FieldNamesMatcherEditor
      id="names-matcher"
      data={data}
      matcher={fieldMatchers.get(FieldMatcherID.byNames)}
      options={options}
      onChange={jest.fn()}
    />
  );
}

describe('FieldNamesMatcherEditor', () => {
  it('shows the prefix and names in read-only mode', () => {
    setup({ names: ['A', 'B'], mode: ByNamesMatcherMode.exclude, readOnly: true, prefix: 'All except:' });

    expect(screen.getByText('All except:')).toBeInTheDocument();
    expect(screen.getByRole('textbox')).toHaveValue('A, B');
  });

  it('renders the names without a prefix that is not a string', () => {
    // Hand-edited JSON can hold any value here.
    const prefix = { label: 'All except:' } as unknown as string;

    setup({ names: ['A'], readOnly: true, prefix });

    expect(screen.getByRole('textbox')).toHaveValue('A');
    expect(screen.queryByText('All except:')).not.toBeInTheDocument();
  });
});
