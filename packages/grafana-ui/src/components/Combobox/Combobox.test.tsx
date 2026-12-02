import { autoUpdate } from '@floating-ui/react';
import { act, render, screen, fireEvent, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import React from 'react';

import { mockComboboxRect } from '@grafana/test-utils';

import { Drawer } from '../Drawer/Drawer';
import { Field } from '../Forms/Field';
import { Modal } from '../Modal/Modal';

import { Combobox, type ComboboxBaseProps } from './Combobox';
import { type ComboboxOption } from './types';
import { DEBOUNCE_TIME_MS } from './useOptions';

let mockSizeApply: ((args: { availableWidth: number; availableHeight: number }) => void) | undefined;

jest.mock('@floating-ui/react', () => {
  const actual = jest.requireActual('@floating-ui/react');

  return {
    ...actual,
    autoUpdate: jest.fn((...args) => actual.autoUpdate(...args)),
    size: jest.fn((options) => {
      mockSizeApply = options.apply;
      return actual.size(options);
    }),
  };
});

const mockAutoUpdate = jest.mocked(autoUpdate);

// Mock data for the Combobox options
const options: ComboboxOption[] = [
  { label: 'Option 1', value: '1' },
  { label: 'Option 2', value: '2' },
  { label: 'Option 3', value: '3', description: 'This is option 3' },
  { label: 'Option 4', value: '4' },
];
const optionsWithGroups: ComboboxOption[] = [
  { label: 'Option 1', value: '1', group: 'Group 1' },
  { label: 'Option 2', value: '2' },
  { label: 'Option 3', value: '3', group: 'Group 1' },
  { label: 'Option 4', value: '4' },
  { label: 'Option 5', value: '5', group: 'Group 2' },
  { label: 'Option 6', value: '6', group: 'Group 2' },
];
const numericOptions: Array<ComboboxOption<number>> = [
  { label: 'Option 0', value: 0 },
  { label: 'Option 1', value: 1 },
  { label: 'Option 2', value: 2 },
  { label: 'Option 3', value: 3 },
];
const iconOptions: Array<ComboboxOption<string>> = [
  { label: 'Option 1', value: '1', icon: 'keyboard' },
  { label: 'Option 2', value: '2', icon: 'text-fields' },
  { label: 'Option 3', value: '3', description: 'This is option 3', icon: 'user' },
  { label: 'Option 4', value: '4', icon: 'add-user' },
];

interface StatefulComboboxProps<T extends string | number> {
  options: ComboboxBaseProps<T>['options'];
  initialValue?: T | ComboboxOption<T> | null;
  onChange: (option: ComboboxOption<T> | null) => void;
  isClearable?: boolean;
  createCustomValue?: boolean;
  renderOption?: ComboboxBaseProps<T>['renderOption'];
}

// Combobox shows the controlled `value` once the menu closes, so tests that check the input after a pick need a
// parent that applies it.
function StatefulCombobox<T extends string | number>({
  initialValue = null,
  onChange,
  isClearable,
  ...rest
}: StatefulComboboxProps<T>) {
  const [value, setValue] = React.useState(initialValue);
  const handleChange = (option: ComboboxOption<T> | null) => {
    setValue(option);
    onChange(option);
  };

  return isClearable ? (
    <Combobox {...rest} isClearable value={value} onChange={handleChange} />
  ) : (
    <Combobox {...rest} value={value} onChange={handleChange} />
  );
}

describe('Combobox', () => {
  let user: ReturnType<typeof userEvent.setup>;

  beforeEach(() => {
    user = userEvent.setup({ applyAccept: false });
  });

  const onChangeHandler = jest.fn();
  beforeAll(() => {
    mockComboboxRect();
  });

  afterEach(() => {
    onChangeHandler.mockReset();
    mockAutoUpdate.mockReset();
  });

  it('renders without error', () => {
    render(<Combobox options={options} value={null} onChange={onChangeHandler} />);
    expect(screen.getByRole('combobox')).toBeInTheDocument();
  });

  it.each([false, true])('forwards data attributes to the combobox input with auto size %s', (autoSize) => {
    render(
      <Combobox
        options={options}
        onChange={onChangeHandler}
        data-analytics-id="datasource_picked"
        {...(autoSize ? { width: 'auto', minWidth: 10 } : { width: 30 })}
      />
    );

    expect(screen.getByRole('combobox')).toHaveAttribute('data-analytics-id', 'datasource_picked');
  });

  it('keeps data-testid alongside other data attributes', () => {
    render(
      <Combobox
        options={options}
        onChange={onChangeHandler}
        data-testid="my-combobox"
        data-analytics-id="datasource_picked"
      />
    );

    const input = screen.getByTestId('my-combobox');
    expect(input).toHaveAttribute('role', 'combobox');
    expect(input).toHaveAttribute('data-analytics-id', 'datasource_picked');
  });

  it('does not forward props that are not data attributes to the input', () => {
    const spreadProps = { title: 'Spread title', 'data-analytics-id': 'datasource_picked' };
    render(<Combobox options={options} onChange={onChangeHandler} {...spreadProps} />);

    const input = screen.getByRole('combobox');
    expect(input).toHaveAttribute('data-analytics-id', 'datasource_picked');
    expect(input).not.toHaveAttribute('title');
  });

  it.each([false, true])(
    'exposes the input ref and preserves dropdown positioning with auto size %s',
    async (autoSize) => {
      const inputRef = React.createRef<HTMLInputElement>();
      render(
        <Combobox
          options={options}
          onChange={onChangeHandler}
          inputRef={inputRef}
          {...(autoSize ? { width: 'auto', minWidth: 10 } : { width: 30 })}
        />
      );

      expect(inputRef.current).toBe(screen.getByRole('combobox'));
      act(() => inputRef.current?.focus());
      expect(screen.getByRole('combobox')).toHaveFocus();

      await user.click(screen.getByRole('combobox'));
      await user.click(await screen.findByRole('option', { name: 'Option 2' }));

      expect(onChangeHandler).toHaveBeenCalledWith({ label: 'Option 2', value: '2' });
      expect(mockAutoUpdate).toHaveBeenCalledWith(inputRef.current, expect.any(HTMLDivElement), expect.any(Function));
    }
  );

  it('does not observe floating element changes while hidden in collapsed details', () => {
    const renderCombobox = () => (
      <details>
        <summary>Options</summary>
        <Combobox options={options} value={null} onChange={onChangeHandler} />
      </details>
    );
    const { rerender } = render(renderCombobox());

    rerender(renderCombobox());

    expect(mockAutoUpdate).not.toHaveBeenCalled();
  });

  it('observes floating element changes while the menu is open', async () => {
    render(<Combobox options={options} value={null} onChange={onChangeHandler} />);

    await user.click(screen.getByRole('combobox'));

    await waitFor(() => {
      expect(mockAutoUpdate).toHaveBeenCalledTimes(1);
    });
  });

  it('does not update its input for an unchanged floating size measurement', () => {
    const removeAttribute = jest.spyOn(HTMLInputElement.prototype, 'removeAttribute');
    render(<Combobox options={[]} value={null} onChange={onChangeHandler} aria-label="Options" />);

    expect(screen.getByRole('combobox', { name: 'Options', hidden: true })).toBeInTheDocument();

    act(() => {
      mockSizeApply?.({ availableWidth: 500, availableHeight: 400 });
    });
    removeAttribute.mockClear();

    act(() => {
      mockSizeApply?.({ availableWidth: 500, availableHeight: 400 });
    });

    // React does `element.name = ""` + `element.removeAttribute('name')` when updating the input
    // causing the DOM node to be updated without any visible attribute change
    expect(removeAttribute).not.toHaveBeenCalledWith('name');
    removeAttribute.mockRestore();
  });

  it('should allow selecting a value by clicking directly', async () => {
    render(<StatefulCombobox options={options} onChange={onChangeHandler} />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);

    const item = await screen.findByRole('option', { name: 'Option 1' });
    await userEvent.click(item);
    expect(screen.getByDisplayValue('Option 1')).toBeInTheDocument();
    expect(onChangeHandler).toHaveBeenCalledWith(options[0]);
  });

  it('shows the placeholder with the menu open when value is null', async () => {
    render(<Combobox options={options} value={null} onChange={onChangeHandler} placeholder="Select an option" />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);

    expect(input).toHaveAttribute('placeholder', 'Select an option');
  });

  it('shows the placeholder with the menu open when value is undefined', async () => {
    render(<Combobox options={options} value={undefined} onChange={onChangeHandler} placeholder="Select an option" />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);

    expect(input).toHaveAttribute('placeholder', 'Select an option');
  });

  it('renders icon for selected option', async () => {
    render(<Combobox options={iconOptions} value={'1'} onChange={onChangeHandler} placeholder="Select an option" />);
    expect(screen.getByDisplayValue('Option 1')).toBeInTheDocument();
    expect(screen.getByTestId('icon-keyboard')).toBeVisible();
  });

  it('renders the option icon over the prefix icon', async () => {
    render(
      <Combobox
        prefixIcon={'ai'}
        options={iconOptions}
        value={'1'}
        onChange={onChangeHandler}
        placeholder="Select an option"
      />
    );
    expect(screen.getByDisplayValue('Option 1')).toBeInTheDocument();
    expect(screen.getByTestId('icon-keyboard')).toBeInTheDocument();
    expect(screen.queryByTestId('icon-ai')).not.toBeInTheDocument();
  });

  it('icon renders in options', async () => {
    render(<StatefulCombobox options={iconOptions} initialValue={'1'} onChange={onChangeHandler} />);
    await userEvent.click(screen.getByRole('combobox'));
    expect(screen.getByText('Option 2')).toBeVisible();
    expect(screen.getByTestId('icon-text-fields')).toBeVisible();
    await userEvent.click(screen.getByText('Option 2'));
    expect(screen.getByDisplayValue('Option 2')).toBeInTheDocument();
    expect(onChangeHandler).toHaveBeenCalledWith(iconOptions[1]);
  });

  it('renders custom options in a virtualized list', async () => {
    const largeOptions: Array<ComboboxOption<string>> = Array.from({ length: 1000 }, (_, index) => ({
      label: `Option ${index}`,
      value: String(index),
    }));

    render(
      <Combobox
        options={largeOptions}
        value={null}
        onChange={onChangeHandler}
        renderOption={(option) => <span>Custom content {option.label}</span>}
      />
    );
    await user.click(screen.getByRole('combobox'));

    expect(await screen.findByText('Custom content Option 0')).toBeVisible();
    expect(screen.getAllByRole('option').length).toBeLessThan(50); // not everything is rendered!
    expect(screen.queryByText('Custom content Option 999')).not.toBeInTheDocument();
  });

  it('selects the source option from a custom descendant and keeps its string label in the input', async () => {
    render(
      <StatefulCombobox
        options={options}
        onChange={onChangeHandler}
        renderOption={(option) => (
          <span>
            Custom content for <strong data-testid={`custom-option-${option.value}`}>{option.label}</strong>
          </span>
        )}
      />
    );

    await user.click(screen.getByRole('combobox'));
    await user.click(await screen.findByTestId('custom-option-2'));

    expect(onChangeHandler).toHaveBeenCalledTimes(1);
    expect(onChangeHandler).toHaveBeenCalledWith(options[1]);
    expect(screen.getByRole('combobox')).toHaveValue('Option 2');
  });

  it('selects an option with custom content by keyboard', async () => {
    render(
      <StatefulCombobox
        options={options}
        onChange={onChangeHandler}
        renderOption={(option) => <span>{option.label} custom</span>}
      />
    );

    const input = screen.getByRole('combobox');
    await user.click(input);
    await user.keyboard('{ArrowDown}{ArrowDown}{Enter}');

    expect(onChangeHandler).toHaveBeenCalledWith(options[2]);
    expect(input).toHaveValue('Option 3');
  });

  it('selects value by clicking that needs scrolling', async () => {
    render(<StatefulCombobox options={options} onChange={onChangeHandler} />);

    await userEvent.click(screen.getByRole('combobox'));
    fireEvent.scroll(screen.getByRole('listbox'), { target: { scrollY: 200 } });
    await userEvent.click(screen.getByText('Option 4'));

    expect(screen.getByDisplayValue('Option 4')).toBeInTheDocument();
    expect(onChangeHandler).toHaveBeenCalledWith(options[3]);
  });

  it('selects value by searching and pressing enter', async () => {
    render(<StatefulCombobox options={options} onChange={onChangeHandler} />);

    const input = screen.getByRole('combobox');
    await userEvent.type(input, 'Option 3');
    await userEvent.keyboard('{ArrowDown}{Enter}');

    expect(onChangeHandler).toHaveBeenCalledWith(options[2]);
    expect(screen.getByDisplayValue('Option 3')).toBeInTheDocument();
  });

  it('closes the menu on Enter when no option matches the search', async () => {
    render(<Combobox options={options} value={null} onChange={onChangeHandler} />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);
    await userEvent.keyboard('zzz{Enter}');

    expect(input).toHaveAttribute('aria-expanded', 'false');
    expect(onChangeHandler).not.toHaveBeenCalled();
  });

  it('selects value by using keyboard only', async () => {
    render(<StatefulCombobox options={options} onChange={onChangeHandler} />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);

    await userEvent.keyboard('{ArrowDown}{ArrowDown}{Enter}'); // Focus is at index 0 to start with

    expect(onChangeHandler).toHaveBeenCalledWith(options[2]);
    expect(screen.getByDisplayValue('Option 3')).toBeInTheDocument();
  });

  it('points aria-activedescendant at the highlighted option', async () => {
    render(<Combobox options={options} value={null} onChange={onChangeHandler} />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);
    await userEvent.keyboard('{ArrowDown}');

    const activeId = input.getAttribute('aria-activedescendant');
    expect(activeId).toBeTruthy();
    expect(document.getElementById(activeId!)).toBe(screen.getByRole('option', { name: 'Option 2' }));
  });

  it('clears selected value', async () => {
    render(
      <StatefulCombobox options={options} initialValue={options[1].value} onChange={onChangeHandler} isClearable />
    );

    expect(screen.getByDisplayValue('Option 2')).toBeInTheDocument();
    const input = screen.getByRole('combobox');
    await userEvent.click(input);

    const clearButton = screen.getByTitle('Clear value');
    await userEvent.click(clearButton);

    expect(onChangeHandler).toHaveBeenCalledWith(null);
    expect(screen.queryByDisplayValue('Option 2')).not.toBeInTheDocument();
  });

  it.each(['very valid value', '', 0])('should handle an option with %p as a value', async (val) => {
    const options = [
      { label: 'Second option', value: '2' },
      { label: 'Default', value: val },
    ];

    const ControlledCombobox = () => {
      const [value, setValue] = React.useState<string | number | null>(null);

      return (
        <Combobox
          options={options}
          value={value}
          onChange={(opt) => {
            setValue(opt.value);
          }}
        />
      );
    };

    render(<ControlledCombobox />);

    const input = screen.getByRole('combobox');
    await userEvent.click(input);
    await userEvent.click(screen.getByRole('option', { name: 'Default' }));
    expect(screen.getByDisplayValue('Default')).toBeInTheDocument();

    await userEvent.click(input);

    expect(screen.getByRole('option', { name: 'Default' })).toHaveAttribute('aria-selected', 'true');
  });

  it('does not show a hanging 0 when the value is 0', async () => {
    render(
      <Combobox options={numericOptions} value={numericOptions[0].value} onChange={onChangeHandler} isClearable />
    );
    expect(screen.getByDisplayValue('Option 0')).toBeInTheDocument();
    expect(screen.queryByText('0')).not.toBeInTheDocument();
  });

  describe('groups', () => {
    it('renders group headers', async () => {
      const options = [
        { label: 'Option 1', value: '1', group: 'Group 1' },
        { label: 'Option 2', value: '2', group: 'Group 1' },
        { label: 'Option 3', value: '3', group: 'Group 2' },
        { label: 'Option 4', value: '4', group: 'Group 2' },
      ];

      render(<Combobox options={options} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      expect(screen.getByText('Group 1')).toBeInTheDocument();
      expect(screen.getByText('Group 2')).toBeInTheDocument();
    });

    it('sorts options within groups', async () => {
      const options = [
        { label: 'Option 1', value: '1', group: 'Group 1' },
        { label: 'Option 2', value: '2', group: 'Group 2' },
        { label: 'Option 3', value: '3', group: 'Group 1' },
        { label: 'Option 4', value: '4', group: 'Group 2' },
        { label: 'Option 5', value: '5', group: 'Group 2' },
        { label: 'Option 6', value: '6', group: 'Group 1' },
      ];

      render(<Combobox options={options} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      const allHeaders = await screen.findAllByTestId('combobox-option-group');
      expect(allHeaders).toHaveLength(2);

      const listbox = await screen.findByRole('listbox');
      expect(listbox).toHaveTextContent(
        ['Group 1', 'Option 1', 'Option 3', 'Option 6', 'Group 2', 'Option 2', 'Option 4', 'Option 5'].join('')
      );
    });

    it('puts ungrouped options relative to first occurrence', async () => {
      render(<Combobox options={optionsWithGroups} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      const listbox = await screen.findByRole('listbox');
      expect(listbox).toHaveTextContent(
        ['Group 1', 'Option 1', 'Option 3', 'Option 2', 'Option 4', 'Group 2', 'Option 5', 'Option 6'].join('')
      );
    });

    it('does not render group header labels for ungrouped options', async () => {
      render(<Combobox options={optionsWithGroups} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      const allHeaders = await screen.findAllByTestId('combobox-option-group');

      expect(allHeaders[0]).toHaveTextContent('Group 1');
      expect(allHeaders[1]).toHaveTextContent('');
    });

    it('does not render a top border for the first group header', async () => {
      render(<Combobox options={optionsWithGroups} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      const allHeaders = await screen.findAllByRole('presentation');

      expect(allHeaders[0]).toHaveStyle('border-top: none');
    });
  });

  describe('size support', () => {
    // eslint-disable-next-line jest/expect-expect
    it('should require minWidth to be set with auto width', () => {
      // @ts-expect-error
      render(<Combobox options={options} value={null} onChange={onChangeHandler} width="auto" />);
    });

    it('should change width when typing things with auto width', async () => {
      render(<Combobox options={options} value={null} onChange={onChangeHandler} width="auto" minWidth={2} />);

      const input = screen.getByRole('combobox');
      const inputWrapper = screen.getByTestId('input-wrapper');
      const initialWidth = getComputedStyle(inputWrapper).width;

      await user.type(input, 'very very long value');

      const newWidth = getComputedStyle(inputWrapper).width;

      expect(initialWidth).not.toBe(newWidth);
    });

    it('should not change width when typing things with fixed width', async () => {
      render(<Combobox options={options} value={null} onChange={onChangeHandler} width={2} />);
      const input = screen.getByRole('combobox');

      const inputWrapper = screen.getByTestId('input-wrapper');
      const initialWidth = getComputedStyle(inputWrapper).width;

      await user.type(input, 'very very long value');

      const newWidth = getComputedStyle(inputWrapper).width;

      expect(initialWidth).toBe(newWidth);
    });

    it('should show "No options found" when filtering returns no results', async () => {
      render(<Combobox options={options} value={null} onChange={onChangeHandler} width="auto" minWidth={2} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.type(input, 'zzz');

      expect(screen.getByText('No options found.')).toBeInTheDocument();
    });
  });

  describe('with a value already selected', () => {
    it('shows an empty text input when opening the menu', async () => {
      const selectedValue = options[0].value;
      render(<Combobox options={options} value={selectedValue} onChange={onChangeHandler} />);
      expect(screen.getByRole('combobox')).toBeInTheDocument();

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      expect(input).toHaveValue('');
    });

    it('shows all options unfiltered when opening the menu', async () => {
      const selectedValue = options[0].value;
      render(<Combobox options={options} value={selectedValue} onChange={onChangeHandler} />);
      expect(screen.getByRole('combobox')).toBeInTheDocument();

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      const optionsEls = await screen.findAllByRole('option');
      expect(optionsEls).toHaveLength(options.length);
    });

    it('shows the current selected value as the placeholder of the input', async () => {
      const selectedValue = options[0].value;
      render(<Combobox options={options} value={selectedValue} onChange={onChangeHandler} />);
      expect(screen.getByRole('combobox')).toBeInTheDocument();

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      expect(input).toHaveAttribute('placeholder', options[0].label);
    });

    it('exiting the menu without selecting an item restores the value to the text input', async () => {
      const selectedValue = options[0].value;
      render(<Combobox options={options} value={selectedValue} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.type(input, 'Option 3');
      await userEvent.keyboard('{Esc}');

      expect(onChangeHandler).not.toHaveBeenCalled();
      expect(input).toHaveValue('Option 1');
    });
  });

  describe('when the parent does not apply a change to value', () => {
    it('shows the label of the current value again after a pick', async () => {
      render(<Combobox options={options} value={options[0].value} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.click(screen.getByRole('option', { name: 'Option 2' }));

      expect(onChangeHandler).toHaveBeenCalledWith(options[1]);
      expect(input).toHaveAttribute('aria-expanded', 'false');
      expect(input).toHaveValue('Option 1');
    });

    it('shows the label of the current value again after a clear', async () => {
      render(<Combobox options={options} value={options[1].value} onChange={onChangeHandler} isClearable />);

      await user.click(screen.getByTitle('Clear value'));

      expect(onChangeHandler).toHaveBeenCalledWith(null);
      expect(screen.getByRole('combobox')).toHaveValue('Option 2');
    });

    it('keeps the label when Escape is pressed on a closed input that cannot be cleared', async () => {
      render(<Combobox options={options} value={options[0].value} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      act(() => input.focus());
      await user.keyboard('{Escape}');

      expect(onChangeHandler).not.toHaveBeenCalled();
      expect(input).toHaveValue('Option 1');
    });

    it('shows the label of the current value once a parent controlling isOpen closes the menu', async () => {
      const { rerender } = render(
        <Combobox options={options} value={options[0].value} onChange={onChangeHandler} isOpen />
      );

      await user.click(screen.getByRole('option', { name: 'Option 2' }));
      expect(onChangeHandler).toHaveBeenCalledWith(options[1]);

      rerender(<Combobox options={options} value={options[0].value} onChange={onChangeHandler} isOpen={false} />);

      expect(screen.getByRole('combobox')).toHaveValue('Option 1');
    });

    it('shows the pick once the parent applies it later', async () => {
      const { rerender } = render(<Combobox options={options} value={options[0].value} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.click(screen.getByRole('option', { name: 'Option 2' }));
      expect(input).toHaveValue('Option 1');

      rerender(<Combobox options={options} value={options[1].value} onChange={onChangeHandler} />);

      expect(input).toHaveValue('Option 2');
    });
  });

  describe('create custom value', () => {
    it('should allow creating a custom value', async () => {
      const onChangeHandler = jest.fn();
      render(<StatefulCombobox options={options} onChange={onChangeHandler} createCustomValue />);
      const input = screen.getByRole('combobox');
      await userEvent.type(input, 'Use custom value');
      await userEvent.keyboard('{Enter}');

      expect(screen.getByDisplayValue('Use custom value')).toBeInTheDocument();
      expect(onChangeHandler).toHaveBeenCalledWith(expect.objectContaining({ description: 'Use custom value' }));
    });

    it('should not allow creating a custom value when it is an existing value', async () => {
      const onChangeHandler = jest.fn();
      render(<StatefulCombobox options={options} onChange={onChangeHandler} createCustomValue />);
      const input = screen.getByRole('combobox');
      await userEvent.type(input, '4');
      await userEvent.keyboard('{Enter}');
      expect(screen.queryByDisplayValue('Use custom value')).not.toBeInTheDocument();
      expect(screen.getByDisplayValue('Option 4')).toBeInTheDocument();
      expect(onChangeHandler).toHaveBeenCalledWith(expect.objectContaining({ value: '4' }));
      expect(onChangeHandler).not.toHaveBeenCalledWith(expect.objectContaining({ description: 'Use custom value' }));
    });

    it('should provide custom string when all options are numbers', async () => {
      const options = [
        { label: '1', value: 1 },
        { label: '2', value: 2 },
        { label: '3', value: 3 },
      ];

      const onChangeHandler = jest.fn();

      render(<StatefulCombobox options={options} onChange={onChangeHandler} createCustomValue />);
      const input = screen.getByRole('combobox');

      await userEvent.type(input, 'Use custom value');
      await userEvent.keyboard('{Enter}');

      expect(screen.getByDisplayValue('Use custom value')).toBeInTheDocument();
      expect(typeof onChangeHandler.mock.calls[0][0].value === 'string').toBeTruthy();
      expect(typeof onChangeHandler.mock.calls[0][0].value === 'number').toBeFalsy();

      await userEvent.click(input);
      await userEvent.keyboard('{Enter}'); // Select 1 as the first option
      expect(typeof onChangeHandler.mock.calls[1][0].value === 'string').toBeFalsy();
      expect(typeof onChangeHandler.mock.calls[1][0].value === 'number').toBeTruthy();
    });

    it('uses default content for a numeric custom-value row', async () => {
      const numericOptions: Array<ComboboxOption<number>> = [
        { label: 'One', value: 1 },
        { label: 'Two', value: 2 },
      ];

      render(
        <Combobox<number>
          options={numericOptions}
          value={null}
          onChange={onChangeHandler}
          createCustomValue
          renderOption={(option) => <span>Number {option.value.toFixed(2)}</span>}
        />
      );

      const input = screen.getByRole('combobox');
      await user.click(input);
      expect(await screen.findByText('Number 1.00')).toBeVisible();

      await user.type(input, 'custom');

      expect(await screen.findByText('custom')).toBeVisible();
      expect(screen.getByText('Use custom value')).toBeVisible();
    });
  });

  describe('async', () => {
    let user: ReturnType<typeof userEvent.setup>;

    beforeAll(() => {
      user = userEvent.setup({ delay: null });
    });

    beforeAll(() => {
      jest.useFakeTimers();
    });

    afterAll(() => {
      jest.useRealTimers();
    });

    // Assume that most apis only return with the value
    const simpleAsyncOptions = [{ value: 'Option 1' }, { value: 'Option 2' }, { value: 'Option 3' }];

    it('loads async options when mounted with controlled isOpen', async () => {
      const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));
      render(
        <React.StrictMode>
          <Combobox options={asyncOptions} value={null} onChange={onChangeHandler} isOpen />
        </React.StrictMode>
      );

      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));

      expect(asyncOptions).toHaveBeenCalledTimes(1);
      expect(asyncOptions).toHaveBeenCalledWith('');
      expect(screen.getByRole('option', { name: 'Option 1' })).toBeInTheDocument();
    });

    it('loads async options once when opening a controlled Combobox', async () => {
      const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));

      function ControlledCombobox() {
        const [isOpen, setIsOpen] = React.useState(false);
        return (
          <Combobox
            options={asyncOptions}
            value={null}
            onChange={onChangeHandler}
            isOpen={isOpen}
            onIsOpenChange={setIsOpen}
          />
        );
      }

      render(<ControlledCombobox />);
      await user.click(screen.getByRole('combobox'));
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));

      expect(asyncOptions).toHaveBeenCalledTimes(1);
      expect(asyncOptions).toHaveBeenCalledWith('');
      expect(screen.getByRole('option', { name: 'Option 1' })).toBeInTheDocument();
    });

    it('preserves the search when opening a controlled Combobox is delayed', async () => {
      const asyncOptions = jest.fn((searchTerm: string) =>
        Promise.resolve(searchTerm === 'O' ? [{ value: 'Only match' }] : [{ value: 'Unfiltered option' }])
      );

      const { rerender } = render(
        <Combobox options={asyncOptions} value={null} onChange={onChangeHandler} isOpen={false} />
      );
      const input = screen.getByRole('combobox');
      await user.type(input, 'O');
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));

      rerender(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} isOpen />);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));

      expect(input).toHaveValue('O');
      expect(asyncOptions).toHaveBeenCalledTimes(1);
      expect(asyncOptions).toHaveBeenCalledWith('O');
      expect(screen.getByRole('option', { name: 'Only match' })).toBeInTheDocument();
      expect(screen.queryByRole('option', { name: 'Unfiltered option' })).not.toBeInTheDocument();
    });

    it('should allow async options', async () => {
      const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);

      await act(async () => jest.advanceTimersByTime(200));

      expect(asyncOptions).toHaveBeenCalled();
    });

    it('should allow async options and select value', async () => {
      const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));
      render(<StatefulCombobox options={asyncOptions} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);

      const item = await screen.findByRole('option', { name: 'Option 3' });
      await user.click(item);

      expect(onChangeHandler).toHaveBeenCalledWith(simpleAsyncOptions[2]);
      expect(screen.getByDisplayValue('Option 3')).toBeInTheDocument();
    });

    it('should ignore late responses', async () => {
      const asyncOptions = jest.fn(async (searchTerm: string) => {
        if (searchTerm === 'a') {
          return new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'first' }]), 1500));
        } else if (searchTerm === 'ab') {
          return new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'second' }]), 500));
        } else if (searchTerm === 'abc') {
          return new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'third' }]), 800));
        }
        return Promise.resolve([]);
      });

      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => {
        await user.keyboard('a');
        jest.advanceTimersByTime(200); // Skip debounce
        await user.keyboard('b');
        jest.advanceTimersByTime(200); // Skip debounce
        await user.keyboard('c');
        jest.advanceTimersByTime(500); // Resolve the second request, should be ignored
      });

      let firstItem = screen.queryByRole('option', { name: 'first' });
      let secondItem = screen.queryByRole('option', { name: 'second' });
      let thirdItem = screen.queryByRole('option', { name: 'third' });

      expect(firstItem).not.toBeInTheDocument();
      expect(secondItem).not.toBeInTheDocument();
      expect(thirdItem).not.toBeInTheDocument();

      jest.advanceTimersByTime(800); // Resolve the third request, should be shown

      firstItem = screen.queryByRole('option', { name: 'first' });
      secondItem = screen.queryByRole('option', { name: 'second' });
      thirdItem = await screen.findByRole('option', { name: 'third' });

      expect(firstItem).not.toBeInTheDocument();
      expect(secondItem).not.toBeInTheDocument();
      expect(thirdItem).toBeInTheDocument();

      jest.advanceTimersByTime(1500); // Resolve the first request, should be ignored

      firstItem = screen.queryByRole('option', { name: 'first' });
      secondItem = screen.queryByRole('option', { name: 'second' });
      thirdItem = screen.queryByRole('option', { name: 'third' });

      expect(firstItem).not.toBeInTheDocument();
      expect(secondItem).not.toBeInTheDocument();
      expect(thirdItem).toBeInTheDocument();

      jest.clearAllTimers();
    });

    it('should debounce requests', async () => {
      const asyncSpy = jest.fn();
      const asyncOptions = jest.fn(async () => {
        return new Promise<ComboboxOption[]>(asyncSpy);
      });

      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);

      expect(asyncSpy).not.toHaveBeenCalledTimes(1); // Not called yet
      act(() => jest.advanceTimersByTime(200)); // Add the debounce time
      expect(asyncSpy).toHaveBeenCalledTimes(1); // Then check if called on open
      asyncSpy.mockClear();

      await user.keyboard('a');
      await act(async () => jest.advanceTimersByTime(10));

      await user.keyboard('b');
      await act(async () => jest.advanceTimersByTime(10));

      await user.keyboard('c');
      await act(async () => jest.advanceTimersByTime(200));

      expect(asyncSpy).toHaveBeenCalledTimes(1); // Called only for 'abc'
    });

    it('should debounce to a single request when a re-rendering parent recreates the options function', async () => {
      const loaderSpy = jest.fn((searchTerm: string) => Promise.resolve(simpleAsyncOptions));

      // Mimics consumers like query editors: the parent re-renders on every keystroke and
      // passes an inline arrow as `options`, minting a new function identity each render.
      const Wrapper = () => {
        const [, setKeystrokes] = React.useState(0);
        return (
          <div onKeyDown={() => setKeystrokes((count) => count + 1)}>
            <Combobox options={(inputValue: string) => loaderSpy(inputValue)} value={null} onChange={onChangeHandler} />
          </div>
        );
      };

      render(<Wrapper />);

      const input = screen.getByRole('combobox');
      await user.click(input);

      await user.keyboard('a');
      await act(async () => jest.advanceTimersByTime(10));
      await user.keyboard('b');
      await act(async () => jest.advanceTimersByTime(10));
      await user.keyboard('c');
      await act(async () => jest.advanceTimersByTime(DEBOUNCE_TIME_MS));

      expect(loaderSpy).toHaveBeenCalledTimes(1);
      expect(loaderSpy).toHaveBeenCalledWith('abc');
    });

    it('should not show an error when a stale request rejects after a newer request has succeeded', async () => {
      jest.spyOn(console, 'error').mockImplementation();

      const asyncOptions = jest.fn(async (searchTerm: string) => {
        if (searchTerm === 'a') {
          return new Promise<ComboboxOption[]>((_resolve, reject) =>
            setTimeout(() => reject(new Error('slow failure')), 1500)
          );
        }
        return new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'fresh result' }]), 500));
      });

      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => {
        await user.keyboard('a');
        jest.advanceTimersByTime(DEBOUNCE_TIME_MS); // Start request A (slow, will reject)
        await user.keyboard('b');
        jest.advanceTimersByTime(DEBOUNCE_TIME_MS); // Start request B (fast, will resolve)
        jest.advanceTimersByTime(500); // Resolve request B
      });

      expect(await screen.findByRole('option', { name: 'fresh result' })).toBeInTheDocument();

      await act(async () => {
        jest.advanceTimersByTime(1500); // Reject request A, long after B already rendered
      });

      expect(screen.queryByText('An error occurred while loading options.')).not.toBeInTheDocument();
      expect(screen.getByRole('option', { name: 'fresh result' })).toBeInTheDocument();
    });

    it('should not load options if unmounted while a debounced load is pending', async () => {
      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();
      const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));

      const { unmount } = render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.keyboard('a'); // Schedule a debounced load

      unmount();

      await act(async () => {
        jest.advanceTimersByTime(DEBOUNCE_TIME_MS * 2);
      });

      expect(asyncOptions).not.toHaveBeenCalled();
      expect(consoleErrorSpy).not.toHaveBeenCalled();
    });

    it('should allow custom value while async is being run', async () => {
      const asyncOptions = jest.fn(async () => {
        return new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'first' }]), 2000));
      });

      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} createCustomValue />);

      const input = screen.getByRole('combobox');
      await user.click(input);

      await user.type(input, 'fir');
      await act(async () => {
        jest.advanceTimersByTime(500); // Custom value while typing
      });

      const customItem = screen.getByRole('option');

      expect(customItem).toHaveTextContent('fir');
      expect(customItem).toHaveTextContent('Use custom value');
    });

    it("doesn't select an earlier search's result while the search for the typed text loads", async () => {
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === 'Bob'
          ? new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'Bob' }]), 1000))
          : Promise.resolve([{ value: 'Alice' }])
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      expect(screen.getByRole('option', { name: 'Alice' })).toBeVisible();

      await user.type(input, 'Bob{Enter}');
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.keyboard('{Enter}');
      await user.click(screen.getByRole('option', { name: 'Alice' }));
      expect(onChangeHandler).not.toHaveBeenCalled();

      await act(async () => jest.advanceTimersByTimeAsync(1000));
      await user.keyboard('{Enter}');
      expect(onChangeHandler).toHaveBeenCalledWith({ value: 'Bob' });
    });

    it('lets the results for the typed search be picked while the same search reloads', async () => {
      const asyncOptions = jest.fn(
        (searchTerm: string) =>
          new Promise<ComboboxOption[]>((resolve) =>
            setTimeout(() => resolve([{ value: `${searchTerm} result` }]), 300)
          )
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.type(input, 'ab');
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS + 300));
      // A quickly deleted typo searches for 'ab' again.
      await user.type(input, 'c{Backspace}', { skipClick: true });
      // Past the debounce, with the repeat request still in flight.
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      expect(asyncOptions).toHaveBeenLastCalledWith('ab');
      await user.click(screen.getByRole('option', { name: 'ab result' }));
      expect(onChangeHandler).toHaveBeenCalledWith({ value: 'ab result' });

      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS + 300));
    });

    it('picks an earlier result that matches the typed custom value with Enter, wherever it is listed', async () => {
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === ''
          ? Promise.resolve([{ value: 'Bob' }, { value: 'Alice' }])
          : new Promise<ComboboxOption[]>(() => {})
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} createCustomValue />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.type(input, 'Alice', { skipClick: true });
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.keyboard('{Enter}');
      expect(onChangeHandler).toHaveBeenLastCalledWith({ value: 'Alice' });
    });

    it('highlights the first fresh result, not the row at the stale highlight', async () => {
      let resolveSearch: (options: ComboboxOption[]) => void = () => {};
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === ''
          ? Promise.resolve([{ value: 'Bob' }, { value: 'Alice' }])
          : new Promise<ComboboxOption[]>((resolve) => {
              resolveSearch = resolve;
            })
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} createCustomValue />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.type(input, 'Alice', { skipClick: true });
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      // The stale 'Alice' row, second in the list, holds the highlight while the search loads.
      expect(screen.getByRole('option', { name: 'Alice' })).toHaveAttribute('aria-selected', 'true');
      await act(async () => resolveSearch([{ value: 'Alice' }, { value: 'Alicia' }]));
      await user.keyboard('{Enter}');
      expect(onChangeHandler).toHaveBeenCalledWith({ value: 'Alice' });
    });

    it("doesn't select a result that arrives while a newer search is debouncing", async () => {
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === 'a'
          ? new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'apple' }]), 300))
          : new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'abacus' }]), 300))
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.type(input, 'a');
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS + 250));
      await user.type(input, 'b');
      // 'a' resolves while 'ab' is still debouncing.
      await act(async () => jest.advanceTimersByTimeAsync(100));
      expect(asyncOptions).not.toHaveBeenCalledWith('ab');
      await user.click(screen.getByRole('option', { name: 'apple' }));
      expect(onChangeHandler).not.toHaveBeenCalled();
    });

    it('keeps the typed search when Enter is pressed before any results arrive', async () => {
      const asyncOptions = jest.fn(
        () => new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'Bob' }]), 1000))
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.type(input, 'Bo{Enter}');
      expect(input).toHaveValue('Bo');
      expect(input).toHaveAttribute('aria-expanded', 'true');
      expect(onChangeHandler).not.toHaveBeenCalled();

      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS + 1000));
      expect(screen.getByRole('option', { name: 'Bob' })).toBeVisible();
    });

    it('lets an earlier result that matches the typed custom value be picked after a failed search', async () => {
      jest.spyOn(console, 'error').mockImplementation();
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === '' ? Promise.resolve([{ value: 'Alice' }]) : Promise.reject(new Error('forbidden'))
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} createCustomValue />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.type(input, 'Alice');
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      expect(screen.getAllByRole('option', { name: /Alice/ })).toHaveLength(1);
      await user.keyboard('{Enter}');
      expect(onChangeHandler).toHaveBeenCalledWith({ value: 'Alice' });
      expect(screen.queryByText('Use custom value')).not.toBeInTheDocument();
    });

    it("doesn't select an earlier search's result after the search for the typed text fails", async () => {
      jest.spyOn(console, 'error').mockImplementation();
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === 'x' ? Promise.reject(new Error('forbidden')) : Promise.resolve([{ value: 'Alice' }])
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.type(input, 'x');
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      expect(screen.getByText('An error occurred while loading options.')).toBeInTheDocument();

      await user.click(screen.getByRole('option', { name: 'Alice' }));
      await user.keyboard('{Enter}');
      expect(onChangeHandler).not.toHaveBeenCalled();
    });

    it('selects the custom value while the search for it loads', async () => {
      const asyncOptions = jest.fn((searchTerm: string) =>
        searchTerm === ''
          ? Promise.resolve([{ value: 'first' }])
          : new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'first' }]), 2000))
      );
      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} createCustomValue />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await act(async () => jest.advanceTimersByTimeAsync(DEBOUNCE_TIME_MS));
      await user.type(input, 'fir{Enter}');
      expect(onChangeHandler).toHaveBeenCalledWith(expect.objectContaining({ value: 'fir' }));
    });

    it('should display message when there is an error loading async options', async () => {
      const fetchData = jest.fn();
      const asyncOptions = fetchData.mockRejectedValue(new Error('Could not retrieve options'));
      const consoleErrorSpy = jest.spyOn(console, 'error').mockImplementation();

      render(<Combobox options={asyncOptions} value={null} onChange={onChangeHandler} />);

      const input = screen.getByRole('combobox');
      await user.click(input);
      await user.type(input, 'test');

      await act(async () => {
        jest.advanceTimersByTimeAsync(500);
      });
      expect(asyncOptions).rejects.toThrow('Could not retrieve options');
      await waitFor(() => expect(consoleErrorSpy).toHaveBeenCalled());

      const emptyMessage = screen.queryByText('An error occurred while loading options.');
      expect(emptyMessage).toBeInTheDocument();

      asyncOptions.mockClear();
    });

    describe('with a value already selected', () => {
      const selectedValue = { value: '1', label: 'Option 1' };

      it('shows an empty text input when opening the menu', async () => {
        const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));
        render(<Combobox options={asyncOptions} value={selectedValue} onChange={onChangeHandler} />);

        const input = screen.getByRole('combobox');
        await user.click(input);

        // Flush out async on open changes
        await act(async () => Promise.resolve());

        expect(input).toHaveValue('');
      });

      it('shows all options unfiltered when opening the menu', async () => {
        const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));
        render(<Combobox options={asyncOptions} value={selectedValue} onChange={onChangeHandler} />);

        const input = screen.getByRole('combobox');
        await user.click(input);

        // Flush out async on open changes
        await act(async () => Promise.resolve());

        const optionsEls = await screen.findAllByRole('option');
        expect(optionsEls).toHaveLength(simpleAsyncOptions.length);
      });

      it('exiting the menu without selecting an item restores the value to the text input', async () => {
        const asyncOptions = jest.fn(async () => {
          return new Promise<ComboboxOption[]>((resolve) => setTimeout(() => resolve([{ value: 'first' }]), 2000));
        });

        render(<Combobox options={asyncOptions} value={selectedValue} onChange={onChangeHandler} createCustomValue />);

        const input = screen.getByRole('combobox');
        await user.click(input);

        await user.type(input, 'Opt');
        await act(async () => {
          jest.advanceTimersByTime(500); // Custom value while typing
        });

        await user.keyboard('{Esc}');

        expect(onChangeHandler).not.toHaveBeenCalled();
        expect(input).toHaveValue('Option 1');
      });

      it('shows loading message', async () => {
        const loadingMessage = 'Loading options...';
        const asyncOptions = jest.fn(() => Promise.resolve(simpleAsyncOptions));
        render(<Combobox options={asyncOptions} onChange={onChangeHandler} />);

        const input = screen.getByRole('combobox');
        await user.click(input);

        await act(async () => jest.advanceTimersByTime(0));

        expect(await screen.findByText(loadingMessage)).toBeInTheDocument();

        await act(async () => jest.advanceTimersByTime(DEBOUNCE_TIME_MS));

        expect(screen.queryByText(loadingMessage)).not.toBeInTheDocument();
      });
    });
  });

  describe('onBlur', () => {
    it('calls onBlur when the input loses focus', async () => {
      const onBlurHandler = jest.fn();
      render(<Combobox options={options} value={null} onChange={onChangeHandler} onBlur={onBlurHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);
      await userEvent.tab();

      expect(onBlurHandler).toHaveBeenCalledTimes(1);
    });

    it('calls onBlur when tabbing away with the menu open', async () => {
      const onBlurHandler = jest.fn();
      render(<Combobox options={options} value={null} onChange={onChangeHandler} onBlur={onBlurHandler} />);

      const input = screen.getByRole('combobox');
      await userEvent.click(input);

      // Menu should be open
      expect(await screen.findByRole('listbox')).toBeInTheDocument();

      await userEvent.tab();

      expect(onBlurHandler).toHaveBeenCalledTimes(1);
    });
  });

  describe('with RTL selectors', () => {
    it('can be selected by label with HTML <label>', () => {
      render(
        <>
          <label htmlFor="country-dropdown">Country</label>
          <Combobox id="country-dropdown" options={options} value={null} onChange={onChangeHandler} />
        </>
      );

      const inputByLabelText = screen.getByLabelText('Country');
      expect(inputByLabelText).toBeInTheDocument();

      const inputByRole = screen.getByRole('combobox', { name: 'Country' });
      expect(inputByRole).toBeInTheDocument();
    });

    it('can be selected by label with @grafana/ui <Field>', () => {
      render(
        <Field label="Country">
          <Combobox id="country-dropdown" options={options} value={null} onChange={onChangeHandler} />
        </Field>
      );

      const inputByLabelText = screen.getByLabelText('Country');
      expect(inputByLabelText).toBeInTheDocument();

      const inputByRole = screen.getByRole('combobox', { name: 'Country' });
      expect(inputByRole).toBeInTheDocument();
    });

    it('can be selected by placeholder', () => {
      render(<Combobox placeholder="Country" options={options} value={null} onChange={onChangeHandler} />);

      const inputByPlaceholderText = screen.getByPlaceholderText('Country');
      expect(inputByPlaceholderText).toBeInTheDocument();
    });
  });

  describe('open state isOpen / onIsOpenChange', () => {
    it('opens the dropdown when parent sets isOpen after interaction (controlled)', async () => {
      const { rerender } = render(
        <Combobox options={options} value={null} onChange={onChangeHandler} isOpen={false} onIsOpenChange={jest.fn()} />
      );
      expect(screen.queryByRole('option', { name: 'Option 1' })).not.toBeInTheDocument();

      rerender(
        <Combobox options={options} value={null} onChange={onChangeHandler} isOpen onIsOpenChange={jest.fn()} />
      );
      expect(await screen.findByRole('option', { name: 'Option 1' })).toBeInTheDocument();
    });

    it('calls onIsOpenChange when the dropdown opens and closes', async () => {
      const onIsOpenChange = jest.fn();
      render(<Combobox options={options} value={null} onChange={onChangeHandler} onIsOpenChange={onIsOpenChange} />);
      const input = screen.getByRole('combobox');
      await user.click(input);
      expect(onIsOpenChange).toHaveBeenLastCalledWith(true);
      await user.keyboard('{Escape}');
      expect(onIsOpenChange).toHaveBeenLastCalledWith(false);
    });

    it('supports controlled isOpen with onIsOpenChange', async () => {
      function Controlled() {
        const [open, setOpen] = React.useState(true);
        return (
          <Combobox options={options} value={null} onChange={onChangeHandler} isOpen={open} onIsOpenChange={setOpen} />
        );
      }
      render(<Controlled />);
      expect(await screen.findByRole('option', { name: 'Option 1' })).toBeInTheDocument();
      await user.keyboard('{Escape}');
      await waitFor(() => {
        expect(screen.queryByRole('option', { name: 'Option 1' })).not.toBeInTheDocument();
      });
    });
  });

  describe('Escape key behavior in overlays', () => {
    it('should not close a Modal when pressing Escape while the menu is open', async () => {
      const onDismiss = jest.fn();
      render(
        <Modal title="Test Modal" isOpen onDismiss={onDismiss}>
          <Combobox options={options} value={null} onChange={jest.fn()} />
        </Modal>
      );

      // Modal auto-focuses the close button on open — wait for focus to settle
      await waitFor(() => expect(screen.getByRole('button', { name: 'Close' })).toHaveFocus());

      const input = screen.getByRole('combobox');
      await user.click(input);
      expect(await screen.findByRole('option', { name: 'Option 1' })).toBeInTheDocument();

      await user.keyboard('{Escape}');
      expect(onDismiss).not.toHaveBeenCalled();
    });

    it('should not close a Drawer when pressing Escape while the menu is open', async () => {
      const onClose = jest.fn();
      render(
        <div className="main-view">
          <Drawer title="Test Drawer" onClose={onClose}>
            <Combobox options={options} value={null} onChange={jest.fn()} />
          </Drawer>
        </div>
      );

      // Drawer auto-focuses the close button on open — wait for focus to settle
      await waitFor(() => expect(screen.getByRole('button', { name: 'Close' })).toHaveFocus());

      const input = screen.getByRole('combobox');
      await user.click(input);
      expect(await screen.findByRole('option', { name: 'Option 1' })).toBeInTheDocument();

      await user.keyboard('{Escape}');
      expect(onClose).not.toHaveBeenCalled();
    });
  });
});

// Type test
(() => {
  // Handler function does not allow null for option.
  function onChangeHandlerNoNull(option: ComboboxOption<string>) {}
  // @ts-expect-error with isClearable set, onChange can pass `null`, so a function that does not accept null
  // is an error. If this line errors, then the conditional typing for onChange has been broken.
  return <Combobox options={options} value={null} onChange={onChangeHandlerNoNull} isClearable />;
})();
