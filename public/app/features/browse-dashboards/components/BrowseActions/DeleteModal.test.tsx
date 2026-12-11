import { render as rtlRender, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { TestProvider } from 'test/helpers/TestProvider';

import { setBackendSrv } from '@grafana/runtime';
import { setupMockServer } from '@grafana/test-utils/server';
import { folderHandlers, getFolderFixtures } from '@grafana/test-utils/unstable';
import { backendSrv } from 'app/core/services/backend_srv';

import { DeleteModal, type Props } from './DeleteModal';

function render(...[ui, options]: Parameters<typeof rtlRender>) {
  rtlRender(<TestProvider>{ui}</TestProvider>, options);
}

const [_, { folderA }] = getFolderFixtures();

setBackendSrv(backendSrv);
const server = setupMockServer();

describe('browse-dashboards DeleteModal', () => {
  const mockOnDismiss = jest.fn();
  const mockOnConfirm = jest.fn();

  const defaultProps: Props = {
    isOpen: true,
    onConfirm: mockOnConfirm,
    onDismiss: mockOnDismiss,
    selectedItems: {
      $all: false,
      folder: {},
      dashboard: {},
      panel: {},
    },
  };

  it('renders a dialog with the correct title', async () => {
    render(<DeleteModal {...defaultProps} />);

    expect(await screen.findByRole('dialog', { name: 'Delete' })).toBeInTheDocument();
  });

  it('displays a `Delete` button', async () => {
    render(<DeleteModal {...defaultProps} />);

    expect(await screen.findByRole('button', { name: 'Delete' })).toBeInTheDocument();
  });

  it('displays a `Cancel` button', async () => {
    render(<DeleteModal {...defaultProps} />);

    expect(await screen.findByRole('button', { name: 'Cancel' })).toBeInTheDocument();
  });

  it('only enables the `Delete` button if the confirmation text is typed', async () => {
    render(<DeleteModal {...defaultProps} />);

    const confirmationInput = await screen.findByPlaceholderText('Type "Delete" to confirm');
    await userEvent.type(confirmationInput, 'Delete');

    expect(await screen.findByRole('button', { name: 'Delete' })).toBeEnabled();
  });

  it('calls onConfirm when clicking the `Delete` button', async () => {
    render(<DeleteModal {...defaultProps} />);

    const confirmationInput = await screen.findByPlaceholderText('Type "Delete" to confirm');
    await userEvent.type(confirmationInput, 'Delete');

    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }));
    expect(mockOnConfirm).toHaveBeenCalled();
  });

  it('calls onDismiss when clicking the `Cancel` button', async () => {
    render(<DeleteModal {...defaultProps} />);

    await userEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
    expect(mockOnDismiss).toHaveBeenCalled();
  });

  it('calls onDismiss when clicking the X', async () => {
    render(<DeleteModal {...defaultProps} />);

    await userEvent.click(await screen.findByRole('button', { name: 'Close' }));
    expect(mockOnDismiss).toHaveBeenCalled();
  });

  it('shows direct counts by resource type from one request for the selected folder', async () => {
    const getCounts = jest.fn(() =>
      HttpResponse.json({
        counts: [
          { resource: 'dashboards', count: 3 },
          { resource: 'alertrules', count: 2 },
          { resource: 'recordingrules', count: 1 },
          { resource: 'librarypanels', count: 2 },
          { resource: 'variables', count: 1 },
          { resource: 'folders', count: 1 },
        ],
      })
    );
    server.use(http.get(`${folderHandlers.FOLDERS}/${folderA.item.uid}/counts`, getCounts));

    render(
      <DeleteModal
        {...defaultProps}
        selectedItems={{
          $all: false,
          folder: {
            [folderA.item.uid]: true,
          },
          dashboard: { 'separately-selected-dashboard': true },
          panel: {},
        }}
      />
    );

    const warning = await screen.findByRole('alert', {
      name: 'Selected folder contains resources that will be deleted',
    });
    expect(warning).toHaveTextContent(
      'Direct contents: 3 dashboards, 2 alert rules, 1 recording rule, 2 library panels, 1 variable, and 1 subfolder. Resources inside subfolders will also be deleted.'
    );
    expect(getCounts).toHaveBeenCalledTimes(1);
  });
});
