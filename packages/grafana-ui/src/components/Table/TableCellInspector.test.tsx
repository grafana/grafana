import { screen, render } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Point } from 'ol/geom';

import { type Field, FieldType } from '@grafana/data';
import { TableCellDisplayMode } from '@grafana/schema';

import { copyTextToClipboard } from '../../utils/copyToClipboard';
import { type CodeMirrorEditorProps } from '../CodeMirror/types';

import { TableCellInspector, TableCellInspectorMode } from './TableCellInspector';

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

  describe('large integers in JSON strings', () => {
    it.each([
      { name: 'array', value: '[9007199254740993]', expected: '[\n  9007199254740993\n]' },
      { name: 'object', value: '{"id":9007199254740993}', expected: '{\n  "id": 9007199254740993\n}' },
      {
        name: 'nested object and array',
        value: '{"ids":[9007199254740993,-9007199254740995],"nested":{"big":123456789012345678901234567890}}',
        expected:
          '{\n  "ids": [\n    9007199254740993,\n    -9007199254740995\n  ],\n  "nested": {\n    "big": 123456789012345678901234567890\n  }\n}',
      },
      {
        name: 'number-looking text inside strings and escaped quotes',
        value: '{"label":"id 9007199254740993 QquotedQ","id":9007199254740993}'.replace(
          /Q/g,
          String.fromCharCode(92) + '"'
        ),
        expected: '{\n  "label": "id 9007199254740993 QquotedQ",\n  "id": 9007199254740993\n}'.replace(
          /Q/g,
          String.fromCharCode(92) + '"'
        ),
      },
      {
        name: 'surrounding whitespace',
        value: '  [9007199254740993] \n',
        expected: '[\n  9007199254740993\n]',
      },
    ])('keeps the original digits in the code editor for a JSON $name', ({ value, expected }) => {
      render(<TableCellInspector value={value} onDismiss={() => {}} mode={TableCellInspectorMode.code} />);
      expect(mockCodeMirrorEditor).toHaveBeenLastCalledWith(expect.objectContaining({ value: expected }));
    });

    it('copies the original digits from the code editor tab', async () => {
      const user = userEvent.setup();
      render(
        <TableCellInspector value={'{"id":9007199254740993}'} onDismiss={() => {}} mode={TableCellInspectorMode.code} />
      );

      await user.click(screen.getByText('Copy to Clipboard'));
      expect(copyTextToClipboard).toHaveBeenLastCalledWith('{\n  "id": 9007199254740993\n}', expect.anything());
    });

    it('keeps a bare large integer string unchanged in the code editor', () => {
      render(<TableCellInspector value="9007199254740993" onDismiss={() => {}} mode={TableCellInspectorMode.code} />);
      expect(mockCodeMirrorEditor).toHaveBeenLastCalledWith(expect.objectContaining({ value: '9007199254740993' }));
    });

    it('keeps the original digits in the plain text tab', () => {
      render(
        <TableCellInspector value={'{"id":9007199254740993}'} onDismiss={() => {}} mode={TableCellInspectorMode.text} />
      );
      expect(screen.getByRole('dialog').querySelector('pre')?.textContent).toBe('{"id":9007199254740993}');
    });

    it('keeps the existing formatting for ordinary JSON', () => {
      render(
        <TableCellInspector
          value={'{"a":[1,{"b":null},[],{}],"c":true,"d":"x","e":-1.5e3}'}
          onDismiss={() => {}}
          mode={TableCellInspectorMode.code}
        />
      );
      expect(mockCodeMirrorEditor).toHaveBeenLastCalledWith(
        expect.objectContaining({
          value:
            '{\n  "a": [\n    1,\n    {\n      "b": null\n    },\n    [],\n    {}\n  ],\n  "c": true,\n  "d": "x",\n  "e": -1.5e3\n}',
        })
      );
    });
  });
});
