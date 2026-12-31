import { EditorState } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createTheme, VariableOrigin } from '@grafana/data';

import { CodeMirrorInlineInput as UnstableCodeMirrorInlineInput } from '../../../unstable';

import { CodeMirrorInlineInput, singleLineFilter, stripNewlinesOnPaste } from './InlineInput';

describe('singleLineFilter', () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
  });

  afterEach(() => {
    document.body.removeChild(container);
  });

  function createEditor(text: string) {
    return new EditorView({
      state: EditorState.create({ doc: text, extensions: [singleLineFilter] }),
      parent: container,
    });
  }

  it('rejects inserting a newline (Enter keypress)', () => {
    const view = createEditor('hello');
    view.dispatch({ changes: { from: 5, insert: '\n' } });
    expect(view.state.doc.lines).toBe(1);
    expect(view.state.doc.toString()).toBe('hello');
    view.destroy();
  });

  it('rejects a transaction that would introduce multiple lines', () => {
    const view = createEditor('a');
    view.dispatch({ changes: { from: 1, insert: 'b\nc' } });
    expect(view.state.doc.lines).toBe(1);
    expect(view.state.doc.toString()).toBe('a');
    view.destroy();
  });

  it('allows single-line insertions', () => {
    const view = createEditor('a');
    view.dispatch({ changes: { from: 1, insert: 'bc' } });
    expect(view.state.doc.toString()).toBe('abc');
    view.destroy();
  });

  it('allows editing text in a doc that already has multiple lines', () => {
    const view = createEditor('one\ntwo');
    view.dispatch({ changes: { from: 7, insert: '!' } });
    expect(view.state.doc.toString()).toBe('one\ntwo!');
    view.destroy();
  });

  it('allows deleting a line break from a multi-line doc', () => {
    const view = createEditor('one\ntwo');
    view.dispatch({ changes: { from: 3, to: 4 } });
    expect(view.state.doc.lines).toBe(1);
    expect(view.state.doc.toString()).toBe('onetwo');
    view.destroy();
  });

  it('allows a change that keeps the line count of a multi-line doc', () => {
    const view = createEditor('one\ntwo');
    view.dispatch({ changes: { from: 3, to: 4, insert: '\nX' } });
    expect(view.state.doc.toString()).toBe('one\nXtwo');
    view.destroy();
  });

  it('rejects adding another line to a multi-line doc', () => {
    const view = createEditor('one\ntwo');
    view.dispatch({ changes: { from: 7, insert: '\nthree' } });
    expect(view.state.doc.lines).toBe(2);
    expect(view.state.doc.toString()).toBe('one\ntwo');
    view.destroy();
  });

  it('allows transactions that do not change the document', () => {
    const view = createEditor('one\ntwo');
    view.dispatch({ selection: { anchor: 2 } });
    expect(view.state.selection.main.anchor).toBe(2);
    view.destroy();
  });
});

describe('stripNewlinesOnPaste', () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement('div');
    document.body.appendChild(container);
  });

  afterEach(() => {
    document.body.removeChild(container);
  });

  function createEditor(text: string) {
    return new EditorView({
      // Paired with singleLineFilter, mirroring the real component: without
      // newline stripping the filter would reject the whole multi-line paste.
      state: EditorState.create({ doc: text, extensions: [stripNewlinesOnPaste, singleLineFilter] }),
      parent: container,
    });
  }

  function paste(view: EditorView, text: string) {
    const event = new Event('paste', { bubbles: true, cancelable: true });
    Object.defineProperty(event, 'clipboardData', { value: { getData: () => text } });
    view.contentDOM.dispatchEvent(event);
  }

  it('collapses a multi-line paste into a single line instead of rejecting it', () => {
    const view = createEditor('');
    paste(view, 'one\ntwo\r\nthree');
    expect(view.state.doc.lines).toBe(1);
    expect(view.state.doc.toString()).toBe('onetwothree');
    view.destroy();
  });

  it('inserts a single-line paste unchanged', () => {
    const view = createEditor('');
    paste(view, 'https://example.com');
    expect(view.state.doc.toString()).toBe('https://example.com');
    view.destroy();
  });
});

describe('CodeMirrorInlineInput', () => {
  const theme = createTheme();

  it('renders the supplied value and accessible name through the unstable export', async () => {
    render(<UnstableCodeMirrorInlineInput value="https://example.com" onChange={jest.fn()} aria-label="URL" />);
    expect(await screen.findByRole('textbox', { name: 'URL' })).toHaveTextContent('https://example.com');
  });

  it('accepts a variable completion after rerendering with equivalent props', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    const suggestion = { value: 'region', label: 'Region', origin: VariableOrigin.Template };
    const options = { separators: ['='], getInsertText: () => '${region:queryparam}' };
    const { rerender } = render(
      <UnstableCodeMirrorInlineInput
        value="tag="
        onChange={onChange}
        variableSuggestions={[suggestion]}
        variableCompletionOptions={options}
      />
    );

    await user.click(await screen.findByRole('textbox'));
    await user.keyboard('{End}{Control>} {/Control}');
    await screen.findByRole('option', { name: /Region/, selected: true });

    rerender(
      <UnstableCodeMirrorInlineInput
        value="tag="
        onChange={onChange}
        variableSuggestions={[suggestion]}
        variableCompletionOptions={{ ...options }}
      />
    );
    await user.keyboard('{Enter}');

    expect(onChange.mock.lastCall?.[0]).toBe('tag=${region:queryparam}');
  });

  it('highlights complete variable references even when there are no suggestions', async () => {
    const onChange = jest.fn();
    const variableSuggestions = [] as const;
    const { rerender } = render(
      <UnstableCodeMirrorInlineInput
        value="${region} ${job} ${incomplete"
        onChange={onChange}
        variableSuggestions={variableSuggestions}
      />
    );
    const textbox = await screen.findByRole('textbox');
    const tokens = Array.from(textbox.querySelectorAll('.cm-variable'));
    expect(tokens.map((token) => token.textContent)).toEqual(['${region}', '${job}']);
    expect(tokens[0]).toHaveStyle({
      color: theme.colors.success.text,
      fontWeight: String(theme.typography.fontWeightMedium),
    });

    rerender(
      <UnstableCodeMirrorInlineInput value="${server}" onChange={onChange} variableSuggestions={variableSuggestions} />
    );
    expect(textbox.querySelector('.cm-variable')).toHaveTextContent('${server}');

    rerender(<UnstableCodeMirrorInlineInput value="${server}" onChange={onChange} />);
    expect(textbox.querySelector('.cm-variable')).toBeNull();
  });

  it('applies the placeholder as aria-placeholder', async () => {
    render(<CodeMirrorInlineInput value="" onChange={jest.fn()} placeholder="Enter a URL" />);
    expect(await screen.findByRole('textbox')).toHaveAttribute('aria-placeholder', 'Enter a URL');
  });

  it('shows the placeholder overlay only while empty', async () => {
    const { rerender } = render(<CodeMirrorInlineInput value="" onChange={jest.fn()} placeholder="Enter a URL" />);
    await screen.findByRole('textbox');
    expect(screen.getByText('Enter a URL')).toBeInTheDocument();

    rerender(<CodeMirrorInlineInput value="http://example.com" onChange={jest.fn()} placeholder="Enter a URL" />);
    expect(screen.queryByText('Enter a URL')).not.toBeInTheDocument();
  });

  it('forwards aria-labelledby to the editable element', async () => {
    render(<CodeMirrorInlineInput value="" onChange={jest.fn()} aria-labelledby="my-label" />);
    expect(await screen.findByRole('textbox')).toHaveAttribute('aria-labelledby', 'my-label');
  });

  it('places the id on a wrapper whose descendant is the contenteditable (e2e selector contract)', async () => {
    const { container } = render(<CodeMirrorInlineInput id="data-link-input" value="" onChange={jest.fn()} />);
    await screen.findByRole('textbox');
    // Mirrors the e2e selector `#data-link-input [contenteditable="true"]`.
    expect(container.querySelector('#data-link-input [contenteditable="true"]')).not.toBeNull();
  });

  it('renders as a plain field, without line-number or fold gutters', async () => {
    const { container } = render(<CodeMirrorInlineInput value="x" onChange={jest.fn()} />);
    await screen.findByRole('textbox');
    // basicSetup's gutters/line numbers would make this read as a code editor,
    // not a text field.
    expect(container.querySelector('.cm-gutters')).toBeNull();
    expect(container.querySelector('.cm-lineNumbers')).toBeNull();
  });

  it('soft-wraps long values instead of clipping them to one row', async () => {
    const { container } = render(<CodeMirrorInlineInput value="x" onChange={jest.fn()} />);
    await screen.findByRole('textbox');
    // `EditorView.lineWrapping` marks the content with this class and sets
    // `white-space: pre-wrap`, so a long value flows onto multiple visual rows.
    expect(container.querySelector('.cm-content.cm-lineWrapping')).not.toBeNull();
  });

  it('fires onChange with the typed value', async () => {
    const onChange = jest.fn();
    const user = userEvent.setup();
    render(<CodeMirrorInlineInput value="" onChange={onChange} />);
    const textbox = await screen.findByRole('textbox');
    await user.click(textbox);
    await user.keyboard('abc');
    expect(onChange).toHaveBeenCalled();
    expect(onChange.mock.calls.at(-1)?.[0]).not.toContain('\n');
  });

  it('keeps a stored multi-line value editable', async () => {
    const onChange = jest.fn();
    const user = userEvent.setup();
    render(<CodeMirrorInlineInput value={'http://a\nb'} onChange={onChange} />);
    const textbox = await screen.findByRole('textbox');
    await user.click(textbox);
    await user.keyboard('{Control>}{End}{/Control}c');
    expect(onChange).toHaveBeenCalled();
    expect(onChange.mock.calls.at(-1)?.[0]).toBe('http://a\nbc');
  });

  it('uses a monospace font by default', async () => {
    const { container } = render(<CodeMirrorInlineInput value="x" onChange={jest.fn()} />);
    await screen.findByRole('textbox');
    // The editor theme sets font-family on the `.cm-editor` root (the `&` rule).
    const editor = container.querySelector('.cm-editor');
    expect(editor).not.toBeNull();
    // Guard against a vacuous pass if jsdom failed to resolve the injected font.
    expect(getComputedStyle(editor!).fontFamily).not.toBe('');
    expect(getComputedStyle(editor!).fontFamily).toBe(theme.typography.fontFamilyMonospace);
  });

  it('uses the body font when monospace is false', async () => {
    const { container } = render(<CodeMirrorInlineInput value="x" onChange={jest.fn()} monospace={false} />);
    await screen.findByRole('textbox');
    const editor = container.querySelector('.cm-editor');
    expect(editor).not.toBeNull();
    // Guard against a vacuous pass if jsdom failed to resolve the injected font.
    expect(getComputedStyle(editor!).fontFamily).not.toBe('');
    expect(getComputedStyle(editor!).fontFamily).toBe(theme.typography.fontFamily);
  });

  it('moves focus to the next element on Tab instead of indenting (no keyboard trap)', async () => {
    const onChange = jest.fn();
    const user = userEvent.setup();
    render(
      <>
        <CodeMirrorInlineInput value="" onChange={onChange} />
        <button>after</button>
      </>
    );
    const textbox = await screen.findByRole('textbox');
    await user.click(textbox);
    expect(textbox).toHaveFocus();
    await user.tab();
    expect(screen.getByRole('button', { name: 'after' })).toHaveFocus();
    // Tab must not have inserted whitespace into the single-line input.
    expect(onChange).not.toHaveBeenCalled();
  });
});
