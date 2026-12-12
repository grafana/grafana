import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { DashboardPanelMenu, type DashboardPanelMenuItem } from './DashboardPanelMenu';

it('shows the shortcut tooltip without intercepting submenu or keyboard navigation', async () => {
  const user = userEvent.setup();
  const recent = 'Add to "Investigation across several regions with a long title"';
  const other = 'A long existing panel action with a submenu';
  const runSubmenuAction = jest.fn();
  const items: DashboardPanelMenuItem[] = [
    { text: recent, onClick: jest.fn(), showLabelTooltipOnOverflow: true },
    { text: other, type: 'submenu', subMenu: [{ text: 'Open details', onClick: runSubmenuAction }] },
  ];
  const model = new DashboardPanelMenu({ items });
  render(<model.Component model={model} />);
  for (const label of [recent, other]) {
    Object.defineProperty(screen.getByText(label), 'scrollWidth', { value: 300 });
  }

  await user.hover(screen.getByRole('menuitem', { name: recent }));
  expect(await screen.findByRole('tooltip')).toHaveTextContent(recent);

  const submenu = screen.getByRole('menuitem', { name: other });
  await user.hover(submenu);
  expect(screen.getByRole('menuitem', { name: 'Open details' })).toBeVisible();
  expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  await user.unhover(submenu);
  const shortcut = screen.getByRole('menuitem', { name: recent });
  act(() => shortcut.focus());
  await user.keyboard('{ArrowDown}');
  expect(submenu).toHaveFocus();
  await user.keyboard('{ArrowRight}');
  await waitFor(() => expect(screen.getByRole('menuitem', { name: 'Open details' })).toHaveFocus());
  await user.keyboard('{Enter}');
  expect(runSubmenuAction).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
});
