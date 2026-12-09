import { render, screen } from '@testing-library/react';
import { useEffect } from 'react';

import { createExtensionSlot } from './extensionSlot';

interface Props {
  value: string;
}

describe('createExtensionSlot', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => {});
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('renders nothing when no component is registered', () => {
    const { Slot, register } = createExtensionSlot<Props>({ getTitle: () => 'failed' });
    register(null);

    const { container } = render(<Slot value="a" />);
    expect(container).toBeEmptyDOMElement();
  });

  it('mounts the registered component once and passes updated props on rerender', () => {
    const onMount = jest.fn();
    const Registered = ({ value }: Props) => {
      useEffect(() => onMount(), []);
      return <div>value: {value}</div>;
    };
    const { Slot, register } = createExtensionSlot<Props>({ getTitle: () => 'failed' });
    register(Registered);

    const { rerender } = render(<Slot value="a" />);
    expect(screen.getByText('value: a')).toBeInTheDocument();

    rerender(<Slot value="b" />);
    expect(screen.getByText('value: b')).toBeInTheDocument();
    expect(onMount).toHaveBeenCalledTimes(1);
  });

  it('shows the error boundary when the registered component throws', () => {
    const Throwing = (_: Props) => {
      throw new Error('boom');
    };
    const { Slot, register } = createExtensionSlot<Props>({ getTitle: () => 'Extension failed to load' });
    register(Throwing);

    render(<Slot value="a" />);
    expect(screen.getByText('Extension failed to load')).toBeInTheDocument();
  });

  it('keeps showing the fallback when props change without unmounting', () => {
    const Registered = ({ value }: Props) => {
      if (value === 'bad') {
        throw new Error('boom');
      }
      return <div>value: {value}</div>;
    };
    const { Slot, register } = createExtensionSlot<Props>({ getTitle: () => 'Extension failed to load' });
    register(Registered);

    const { rerender } = render(<Slot value="bad" />);
    expect(screen.getByText('Extension failed to load')).toBeInTheDocument();

    rerender(<Slot value="good" />);
    expect(screen.getByText('Extension failed to load')).toBeInTheDocument();
    expect(screen.queryByText('value: good')).not.toBeInTheDocument();
  });
});
