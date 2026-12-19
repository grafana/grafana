import { render, screen, fireEvent } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';

import { StringArrayEditor } from './strings';

describe('StringArrayEditor', () => {
  const baseItem = { settings: {} } as Parameters<typeof StringArrayEditor>[0]['item'];
  const emptyContext = { data: [] };

  const StatefulEditor = ({ initial }: { initial: string[] }) => {
    const [value, setValue] = useState(initial);
    return (
      <StringArrayEditor
        value={value}
        onChange={(next) => setValue(next ?? [])}
        item={baseItem}
        context={emptyContext}
      />
    );
  };

  it('renders existing values', () => {
    render(<StringArrayEditor value={['one', 'two']} onChange={jest.fn()} item={baseItem} context={emptyContext} />);

    expect(screen.getByDisplayValue('one')).toBeInTheDocument();
    expect(screen.getByDisplayValue('two')).toBeInTheDocument();
  });

  it('updates an entry on blur when text is non-empty', () => {
    const onChange = jest.fn();
    render(<StringArrayEditor value={['x']} onChange={onChange} item={baseItem} context={emptyContext} />);

    const input = screen.getByDisplayValue('x');
    fireEvent.blur(input, { target: { value: 'updated' } });

    expect(onChange).toHaveBeenCalledWith(['updated']);
  });

  it('removes an entry when cleared on blur', () => {
    const onChange = jest.fn();
    render(<StringArrayEditor value={['only']} onChange={onChange} item={baseItem} context={emptyContext} />);

    const input = screen.getByDisplayValue('only');
    fireEvent.blur(input, { target: { value: '' } });

    expect(onChange).toHaveBeenCalledWith([]);
  });

  it('reaches the remove button with Tab and removes the entry on Enter', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<StringArrayEditor value={['one', 'two']} onChange={onChange} item={baseItem} context={emptyContext} />);

    await user.click(screen.getByDisplayValue('two'));
    await user.tab();
    expect(screen.getByRole('button', { name: 'Remove two' })).toHaveFocus();

    await user.keyboard('{Enter}');

    // Leaving the input saves it on blur before the remove button fires.
    expect(onChange).toHaveBeenCalledTimes(2);
    expect(onChange).toHaveBeenLastCalledWith(['one']);
  });

  it('keeps focus on the remove button when Tab saves an edited entry', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.type(screen.getByDisplayValue('one'), 'X');
    await user.tab();

    expect(screen.getByRole('button', { name: 'Remove oneX' })).toHaveFocus();
  });

  it('shows the remaining entries after removing one', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.type(screen.getByDisplayValue('one'), 'X');
    await user.tab();
    await user.keyboard('{Enter}');

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['two']);
  });

  it('removes an entry with Enter on the focused remove button', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<StringArrayEditor value={['one', 'two']} onChange={onChange} item={baseItem} context={emptyContext} />);

    screen.getByRole('button', { name: 'Remove two' }).focus();
    await user.keyboard('{Enter}');

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith(['one']);
  });

  it('removes an entry with Space on the focused remove button', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<StringArrayEditor value={['one', 'two']} onChange={onChange} item={baseItem} context={emptyContext} />);

    screen.getByRole('button', { name: 'Remove one' }).focus();
    await user.keyboard(' ');

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith(['two']);
  });

  it('does not HTML-escape the value in the remove button name', () => {
    render(<StringArrayEditor value={['a/b & <c>']} onChange={jest.fn()} item={baseItem} context={emptyContext} />);

    expect(screen.getByRole('button', { name: 'Remove a/b & <c>' })).toBeInTheDocument();
  });

  it('names the remove button by position when the value is empty', () => {
    render(<StringArrayEditor value={['one', '']} onChange={jest.fn()} item={baseItem} context={emptyContext} />);

    expect(screen.getByRole('button', { name: 'Remove item 2' })).toBeInTheDocument();
  });

  it('shows the current value when an edited row is changed back from outside', async () => {
    const user = userEvent.setup();
    const ExternalResetEditor = () => {
      const [value, setValue] = useState(['one', 'two']);
      return (
        <>
          <StringArrayEditor
            value={value}
            onChange={(next) => setValue(next ?? [])}
            item={baseItem}
            context={emptyContext}
          />
          <button type="button" onClick={() => setValue(['one', 'two'])}>
            Reset
          </button>
        </>
      );
    };
    render(<ExternalResetEditor />);

    await user.type(screen.getByDisplayValue('one'), 'X');
    await user.tab();
    await user.click(screen.getByRole('button', { name: 'Reset' }));

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['one', 'two']);
  });

  it('keeps focus on an edited row remove button after Shift+Tab from the next row', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.type(screen.getByDisplayValue('one'), 'X');
    await user.tab();
    await user.tab();
    await user.tab({ shift: true });

    expect(screen.getByRole('button', { name: 'Remove oneX' })).toHaveFocus();
  });

  it('removes an edited row with one click while another row has focus', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.type(screen.getByDisplayValue('one'), 'X{Enter}');
    await user.click(screen.getByDisplayValue('two'));
    await user.click(screen.getByRole('button', { name: 'Remove oneX' }));

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['two']);
  });

  it('shows the trimmed text after saving an edit', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.type(screen.getByDisplayValue('one'), 'X  ');
    await user.tab();

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['oneX', 'two']);
  });

  it('removes only the cleared row when its remove button is clicked', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.clear(screen.getByDisplayValue('one'));
    await user.click(screen.getByRole('button', { name: 'Remove one' }));

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['two']);
  });

  it('removes a cleared row when focus tabs past its remove button', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.clear(screen.getByDisplayValue('one'));
    await user.tab();
    expect(screen.getByRole('button', { name: 'Remove one' })).toHaveFocus();
    await user.tab();

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['two']);
  });

  it('keeps a cleared row when focus moves from its remove button back to the input', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two']} />);

    await user.clear(screen.getByDisplayValue('one'));
    await user.tab();
    await user.tab({ shift: true });

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['', 'two']);
  });

  it('removes the clicked row when a cleared row above it is removed on blur', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two', 'three']} />);

    await user.clear(screen.getByDisplayValue('one'));
    await user.click(screen.getByRole('button', { name: 'Remove two' }));

    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['three']);
  });

  it('removes the clicked row when the parent has not passed back the blur removal yet', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(
      <StringArrayEditor value={['one', 'two', 'three']} onChange={onChange} item={baseItem} context={emptyContext} />
    );

    await user.clear(screen.getByDisplayValue('one'));
    await user.click(screen.getByRole('button', { name: 'Remove two' }));

    expect(onChange).toHaveBeenLastCalledWith(['three']);
  });

  it('moves focus to the next row value when tabbing out of a cleared row', async () => {
    const user = userEvent.setup();
    render(<StatefulEditor initial={['one', 'two', 'three']} />);

    await user.clear(screen.getByDisplayValue('one'));
    await user.tab();
    await user.tab();

    expect(screen.getByDisplayValue('two')).toHaveFocus();
    expect(screen.getAllByRole('textbox').map((input) => (input as HTMLInputElement).value)).toEqual(['two', 'three']);
  });

  it('adds a new string from the add row on Enter', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<StringArrayEditor value={[]} onChange={onChange} item={baseItem} context={emptyContext} />);

    await user.click(screen.getByRole('button', { name: /add text/i }));
    const addInput = screen.getByPlaceholderText('Add text');
    await user.type(addInput, 'new{Enter}');

    expect(onChange).toHaveBeenCalledWith(['new']);
  });
});
