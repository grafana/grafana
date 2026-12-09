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

  it('retries after an error when a meaningful input changes, without remounting', () => {
    const onMount = jest.fn();
    const Registered = ({ value }: Props) => {
      useEffect(() => onMount(), []);
      if (value === 'bad') {
        throw new Error('boom');
      }
      return <div>value: {value}</div>;
    };
    const { Slot, register } = createExtensionSlot<Props>({
      getTitle: () => 'Extension failed to load',
      getResetDeps: ({ value }) => [value],
    });
    register(Registered);

    const { rerender } = render(<Slot value="bad" />);
    expect(screen.getByText('Extension failed to load')).toBeInTheDocument();

    rerender(<Slot value="good" />);
    expect(screen.queryByText('Extension failed to load')).not.toBeInTheDocument();
    expect(screen.getByText('value: good')).toBeInTheDocument();

    // the extension mounted once after recovering (the failed render never committed) and is not remounted
    rerender(<Slot value="better" />);
    expect(screen.getByText('value: better')).toBeInTheDocument();
    expect(onMount).toHaveBeenCalledTimes(1);
  });

  it('does not reset or remount when only a callback identity changes', () => {
    interface CbProps {
      value: string;
      onChange: () => void;
    }
    const onMount = jest.fn();
    const Registered = ({ value }: CbProps) => {
      useEffect(() => onMount(), []);
      if (value === 'bad') {
        throw new Error('boom');
      }
      return <div>value: {value}</div>;
    };
    const { Slot, register } = createExtensionSlot<CbProps>({
      getTitle: () => 'Extension failed to load',
      getResetDeps: ({ value }) => [value],
    });
    register(Registered);

    // healthy: new callback identity must not remount
    const view = render(<Slot value="a" onChange={() => {}} />);
    view.rerender(<Slot value="a" onChange={() => {}} />);
    expect(onMount).toHaveBeenCalledTimes(1);
    view.unmount();

    // failed: new callback identity must keep the fallback
    const utils = render(<Slot value="bad" onChange={() => {}} />);
    expect(screen.getByText('Extension failed to load')).toBeInTheDocument();
    utils.rerender(<Slot value="bad" onChange={() => {}} />);
    expect(screen.getByText('Extension failed to load')).toBeInTheDocument();
  });
});
