import { render, screen } from 'test/test-utils';

import * as api from '../../state/api';
import { type LibraryElementConnectionDTO, type LibraryElementDTO } from '../../types';

import { OpenLibraryPanelModal } from './OpenLibraryPanelModal';

jest.mock('../../state/api', () =>
  jest.requireActual('test/helpers/partialMock').partialMock(jest.requireActual('../../state/api'), {
    getLibraryPanelConnectedDashboards: jest.fn(),
    getConnectedDashboards: jest.fn().mockResolvedValue([]),
  })
);

const getConnectedDashboardsSpy = jest.mocked(api.getLibraryPanelConnectedDashboards);

function mockConnections(count: number) {
  const connections = Array.from(
    { length: count },
    (_, i) => ({ connectionUid: `dashboard-${i}` }) as LibraryElementConnectionDTO
  );
  getConnectedDashboardsSpy.mockResolvedValue(connections);
}

const libraryPanel = { uid: 'library-panel-uid' } as LibraryElementDTO;

describe('OpenLibraryPanelModal', () => {
  it.each([
    {
      count: 1,
      text: 'This panel is being used in 1 dashboard. Please choose which dashboard to view the panel in:',
    },
    {
      count: 2,
      text: 'This panel is being used in 2 dashboards. Please choose which dashboard to view the panel in:',
    },
  ])('shows "$text" when the panel is used in $count dashboard(s)', async ({ count, text }) => {
    mockConnections(count);

    render(<OpenLibraryPanelModal libraryPanel={libraryPanel} onDismiss={jest.fn()} />);

    expect(await screen.findByText(text)).toBeInTheDocument();
  });
});
