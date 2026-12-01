import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { store } from '@grafana/data';

import { FeatureControlFloating } from './FeatureControlFloating';
import { FeatureControlContext } from './FeatureControlProvider';

const renderComponent = () =>
  render(
    <FeatureControlContext.Provider
      value={{
        isAccessible: true,
        setIsAccessible: jest.fn(),
        isOpen: true,
        setIsOpen: jest.fn(),
        overrides: [],
        isSuspended: false,
        resetToDefaults: jest.fn(),
        restoreOverrides: jest.fn(),
      }}
    >
      <FeatureControlFloating />
    </FeatureControlContext.Provider>
  );

describe('FeatureControlFloating', () => {
  beforeEach(() => {
    store.delete('grafana.feature-control.collapsed');
  });

  it('collapses to a pill and expands back to the panel', async () => {
    const user = userEvent.setup();
    renderComponent();

    await user.click(screen.getByRole('button', { name: 'Collapse to side' }));
    expect(screen.queryByText('Add new flag override')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Expand feature control' }));
    expect(screen.getByText('Add new flag override')).toBeInTheDocument();
  });

  it('stays collapsed when remounted', async () => {
    const user = userEvent.setup();
    const { unmount } = renderComponent();
    await user.click(screen.getByRole('button', { name: 'Collapse to side' }));
    unmount();

    renderComponent();
    expect(screen.getByRole('button', { name: 'Expand feature control' })).toBeInTheDocument();
  });
});
