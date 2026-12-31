import { screen, render } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Point } from 'ol/geom';

import { type Field, FieldType } from '@grafana/data';
import { TableCellDisplayMode } from '@grafana/schema';

import { copyTextToClipboard } from '../../utils/copyToClipboard';
import { type CodeMirrorEditorProps } from '../CodeMirror/types';

import { TableCellInspector } from './TableCellInspector';
import { TableCellInspectorMode } from './types';

jest.mock('../../utils/copyToClipboard', () => ({
  copyTextToClipboard: jest.fn().mockResolvedValue(undefined),
}));

const mockCodeMirrorEditor = jest.fn(({ value }: CodeMirrorEditorProps) => (
  <div data-testid="code-mirror-editor">{value}</div>
));

jest.mock('../CodeMirror/CodeEditorLazy', () => ({
  CodeMirrorEditor: (props: CodeMirrorEditorProps) => mockCodeMirrorEditor(props),
}));

describe('TableCellInspector', () => {
  beforeEach(() => {
    mockCodeMirrorEditor.mockClear();
  });

  it.each([
    { type: 'string', value: 'simple string' },
    { type: 'number', value: 12345 },
    { type: 'object', value: { key: 'value', anotherKey: 42 } },
    { type: 'array', value: [1, 2, 3, 4, 5] },
    { type: 'null', value: null },
    { type: 'undefined', value: undefined },
  ])('should successfully render for input of type $type', ({ value }) => {
    render(<TableCellInspector value={value} onDismiss={() => {}} mode={TableCellInspectorMode.text} />);
    expect(screen.getByText('Copy to Clipboard')).toBeInTheDocument();
  });

  it('shows the plain text tab without the formatting applied to the code editor', () => {
    render(<TableCellInspector value={'{"region":"eu"}'} onDismiss={() => {}} mode={TableCellInspectorMode.text} />);
    expect(screen.getByText('{"region":"eu"}')).toBeInTheDocument();
  });

  it('keeps the surrounding whitespace of the raw value in the plain text tab', () => {
    render(
      <TableCellInspector value={'  {"region":"eu"} \n'} onDismiss={() => {}} mode={TableCellInspectorMode.text} />
    );
    expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe('  {"region":"eu"} \n');
  });

  it('formats the JSON only in the code editor', () => {
    render(<TableCellInspector value={'{"region":"eu"}'} onDismiss={() => {}} mode={TableCellInspectorMode.code} />);
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('{ "region": "eu" }');
  });

  it('formats geo values as WKT', () => {
    const field: Field = { name: 'geo', type: FieldType.geo, values: [], config: {} };
    render(
      <TableCellInspector
        value={new Point([0, -74.1])}
        field={field}
        formatGeometry={() => 'POINT(0 -74.1)'}
        onDismiss={() => {}}
        mode={TableCellInspectorMode.code}
      />
    );
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('POINT(0 -74.1)');
  });

  it('prefers the legacy displayMode over the cell options type', () => {
    const field: Field = {
      name: 'legacy',
      type: FieldType.other,
      values: [],
      config: {
        custom: { displayMode: TableCellDisplayMode.Sparkline, cellOptions: { type: TableCellDisplayMode.Auto } },
      },
    };
    render(<TableCellInspector value={[1, 2]} field={field} onDismiss={() => {}} mode={TableCellInspectorMode.code} />);
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('[ 1, 2 ]');
  });

  it('formats sparkline values as coordinate tuples', () => {
    const field: Field = {
      name: 'sparkline',
      type: FieldType.other,
      values: [],
      config: { custom: { cellOptions: { type: TableCellDisplayMode.Sparkline } } },
    };
    render(<TableCellInspector value={[1, 2]} field={field} onDismiss={() => {}} mode={TableCellInspectorMode.code} />);
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('[ 1, 2 ]');
  });

  it('shows a JSON null in the code editor', () => {
    render(<TableCellInspector value={null} onDismiss={() => {}} mode={TableCellInspectorMode.code} />);
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('null');
  });

  it('copies the value of the active tab', async () => {
    const user = userEvent.setup();
    render(<TableCellInspector value={'{"region":"eu"}'} onDismiss={() => {}} mode={TableCellInspectorMode.text} />);

    await user.click(screen.getByText('Copy to Clipboard'));
    expect(copyTextToClipboard).toHaveBeenCalledWith('{"region":"eu"}', expect.anything());

    await user.click(screen.getByRole('tab', { name: 'Code editor' }));
    await user.click(screen.getByText('Copy to Clipboard'));
    expect(copyTextToClipboard).toHaveBeenLastCalledWith('{\n  "region": "eu"\n}', expect.anything());
  });

  it('shows the code view in a read-only, wrapping JSON CodeMirror editor', () => {
    render(<TableCellInspector value=' {"a":1} ' onDismiss={() => {}} mode={TableCellInspectorMode.code} />);

    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('{ "a": 1 }');
    expect(mockCodeMirrorEditor).toHaveBeenLastCalledWith(
      expect.objectContaining({
        value: '{\n  "a": 1\n}',
        language: 'json',
        height: '500px',
        readOnly: true,
        lineWrapping: true,
      })
    );
  });

  it('shows the supplied texts instead of formatting the value', async () => {
    const user = userEvent.setup();
    render(
      <TableCellInspector
        value={new Point([0, -74.1])}
        plainText="POINT(0 -74.1)"
        formattedText="POINT (0 -74.1)"
        onDismiss={() => {}}
        mode={TableCellInspectorMode.code}
      />
    );
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('POINT (0 -74.1)');

    await user.click(screen.getByRole('tab', { name: 'Plain text' }));
    expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe('POINT(0 -74.1)');
  });

  it('stays on the active tab when it is clicked again', async () => {
    const user = userEvent.setup();
    render(<TableCellInspector value='{"a":1}' onDismiss={() => {}} mode={TableCellInspectorMode.text} />);

    await user.click(screen.getByRole('tab', { name: 'Plain text' }));
    expect(screen.getByRole('tab', { name: 'Plain text' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText('{"a":1}')).toBeInTheDocument();
  });

  it('switches between the plain text and code views', async () => {
    const user = userEvent.setup();
    render(<TableCellInspector value='{"a":1}' onDismiss={() => {}} mode={TableCellInspectorMode.text} />);

    expect(screen.queryByTestId('code-mirror-editor')).not.toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: 'Code editor' }));
    expect(screen.getByTestId('code-mirror-editor')).toHaveTextContent('{ "a": 1 }');

    await user.click(screen.getByRole('tab', { name: 'Plain text' }));
    expect(screen.queryByTestId('code-mirror-editor')).not.toBeInTheDocument();
    expect(screen.getByText('{"a":1}')).toBeInTheDocument();
  });
});
