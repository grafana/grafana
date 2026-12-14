import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';

import { type DashboardHit } from '@grafana/api-clients/rtkq/dashboard/v0alpha1';
import { setBackendSrv } from '@grafana/runtime';
import { getCustomSearchHandler, searchRoute } from '@grafana/test-utils/handlers';
import server, { setupMockServer } from '@grafana/test-utils/server';

import { type Playlist } from '../../api/clients/playlist/v1';
import { backendSrv } from '../../core/services/backend_srv';

import { PlaylistForm } from './PlaylistForm';
import {
  PLAYLIST_CUSTOM_VIEW_MESSAGE,
  PLAYLIST_CUSTOM_VIEW_TITLE_PARAM,
  PLAYLIST_CUSTOM_VIEW_TOKEN_PARAM,
} from './customView';

setBackendSrv(backendSrv);
setupMockServer();

jest.mock('app/core/components/TagFilter/TagFilter', () => ({
  TagFilter: () => {
    return <>mocked-tag-filter</>;
  },
}));

const originalBroadcastChannel = Object.getOwnPropertyDescriptor(globalThis, 'BroadcastChannel');
const mockBroadcastChannels: Array<{
  name: string;
  onmessage: ((event: MessageEvent) => void) | null;
  close: jest.Mock;
}> = [];

const mockPlaylist: Playlist = {
  apiVersion: 'playlist.grafana.app/v1',
  kind: 'Playlist',
  spec: {
    title: 'A test playlist',
    interval: '10m',
    items: [
      { type: 'dashboard_by_uid', value: 'uid_1' },
      { type: 'dashboard_by_uid', value: 'uid_2' },
      { type: 'dashboard_by_tag', value: 'tag_A' },
    ],
  },
  metadata: {
    name: 'foo',
  },
  status: {},
};

const mockPerItemIntervalPlaylist: Playlist = {
  apiVersion: 'playlist.grafana.app/v1',
  kind: 'Playlist',
  spec: {
    title: 'A test playlist',
    interval: '10m',
    items: [
      { type: 'dashboard_by_uid', value: 'uid_1', interval: '30s' },
      { type: 'dashboard_by_uid', value: 'uid_2' },
    ],
  },
  metadata: {
    name: 'foo',
  },
  status: {},
};

const mockPerItemOptionsPlaylist: Playlist = {
  ...mockPerItemIntervalPlaylist,
  spec: {
    ...mockPerItemIntervalPlaylist.spec!,
    items: [
      {
        type: 'dashboard_by_uid',
        value: 'uid_1',
        interval: '30s',
        dashboardView: { queryString: 'var-host=host1&from=now-6h&to=now' },
      },
      { type: 'dashboard_by_uid', value: 'uid_2', dashboardView: { queryString: 'var-host=host2' } },
    ],
  },
};

const mockEmptyPlaylist: Playlist = {
  apiVersion: 'playlist.grafana.app/v1',
  kind: 'Playlist',
  spec: {
    title: 'A test playlist',
    interval: '10m',
    items: [],
  },
  metadata: {
    name: 'foo',
  },
  status: {},
};

function getTestContext(playlist: Playlist = mockPlaylist, dashboards: DashboardHit[] = []) {
  server.use(getCustomSearchHandler(dashboards));
  const onSubmitMock = jest.fn();
  const { rerender } = render(<PlaylistForm onSubmit={onSubmitMock} playlist={playlist} />);

  return { onSubmitMock, playlist, rerender };
}

function rows() {
  return screen.getAllByRole('row');
}

async function openItemOptions(itemValue: string) {
  const button = within(rowForItem(itemValue)).getByRole('button', { name: 'Settings' });
  if (button.getAttribute('aria-expanded') === 'false') {
    await userEvent.click(button);
  }
}

async function openDashboardLinkPaste(itemValue: string) {
  await openItemOptions(itemValue);
  const row = rowForItem(itemValue);
  if (!within(row).queryByRole('textbox', { name: new RegExp(`dashboard state for ${itemValue}`, 'i') })) {
    await userEvent.click(within(row).getByRole('radio', { name: 'Paste a link to this dashboard' }));
  }
}

function rowForItem(itemValue: string) {
  return rowForTypedItem('dashboard_by_uid', itemValue);
}

function rowForTypedItem(type: 'dashboard_by_uid' | 'dashboard_by_tag', itemValue: string) {
  const cell = screen.getByRole('cell', {
    name: `Playlist item, ${type}, ${itemValue}`,
  });
  const row = cell.closest('[role="row"]');

  if (!row) {
    throw new Error(`Could not find the row for ${itemValue}`);
  }

  return row as HTMLElement;
}

async function deleteItem(row: HTMLElement) {
  await userEvent.click(within(row).getByRole('button', { name: /delete playlist item/i }));
  await userEvent.click(within(row).getByRole('button', { name: 'Delete' }));
}

function holdResponse() {
  let release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { pending, release };
}

describe('PlaylistForm', () => {
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => {});
    mockBroadcastChannels.length = 0;
    Object.defineProperty(globalThis, 'BroadcastChannel', {
      configurable: true,
      value: jest.fn().mockImplementation((name: string) => {
        const channel = { name, onmessage: null, close: jest.fn() };
        mockBroadcastChannels.push(channel);
        return channel;
      }),
    });
  });

  afterAll(() => {
    if (originalBroadcastChannel) {
      Object.defineProperty(globalThis, 'BroadcastChannel', originalBroadcastChannel);
    }
  });

  describe('when mounted with a playlist', () => {
    it('then name field should have correct value', () => {
      getTestContext();

      expect(screen.getByRole('textbox', { name: /name/i })).toHaveValue('A test playlist');
    });

    it('then interval field should have correct value', () => {
      getTestContext();

      expect(screen.getByRole('textbox', { name: 'Interval' })).toHaveValue('10m');
    });

    it('then items row count should be correct', () => {
      getTestContext();

      expect(screen.getAllByRole('row')).toHaveLength(3);
    });

    it('then the first item row should be correct', () => {
      getTestContext();

      expectCorrectRow({ index: 0, type: 'dashboard_by_uid', value: 'uid_1' });
      expectCorrectRow({ index: 1, type: 'dashboard_by_uid', value: 'uid_2' });
      expectCorrectRow({ index: 2, type: 'dashboard_by_tag', value: 'tag_A' });
    });

    it('then an item row label should keep special characters in the item value', () => {
      getTestContext({
        ...mockPlaylist,
        spec: { ...mockPlaylist.spec, items: [{ type: 'dashboard_by_tag', value: 'team/ops & "infra"' }] },
      });

      expect(
        screen.getByRole('cell', { name: 'Playlist item, dashboard_by_tag, team/ops & "infra"' })
      ).toBeInTheDocument();
    });
  });

  describe('when deleting a playlist item', () => {
    it('then the item should be removed and other items should be correct', async () => {
      getTestContext();

      expect(rows()).toHaveLength(3);
      await deleteItem(rows()[2]);
      await waitFor(() => {
        expect(rows()).toHaveLength(2);
      });
      expectCorrectRow({ index: 0, type: 'dashboard_by_uid', value: 'uid_1' });
      expectCorrectRow({ index: 1, type: 'dashboard_by_uid', value: 'uid_2' });
    });
  });

  describe('when submitting the form', () => {
    it('then the correct item should be submitted', async () => {
      const { onSubmitMock } = getTestContext();

      await userEvent.click(screen.getByRole('button', { name: /save/i }));
      expect(onSubmitMock).toHaveBeenCalledTimes(1);
      expect(onSubmitMock).toHaveBeenCalledWith({
        apiVersion: 'playlist.grafana.app/v1',
        kind: 'Playlist',
        spec: {
          title: 'A test playlist',
          interval: '10m',
          items: [
            { type: 'dashboard_by_uid', value: 'uid_1' },
            { type: 'dashboard_by_uid', value: 'uid_2' },
            { type: 'dashboard_by_tag', value: 'tag_A' },
          ],
        },
        metadata: {
          name: 'foo',
        },
        status: {},
      });
    });

    describe('and name is missing', () => {
      it('then an alert should appear and nothing should be submitted', async () => {
        const { onSubmitMock } = getTestContext();

        await userEvent.clear(screen.getByRole('textbox', { name: /name/i }));
        await userEvent.click(screen.getByRole('button', { name: /save/i }));
        expect(screen.getAllByRole('alert')).toHaveLength(1);
        expect(onSubmitMock).not.toHaveBeenCalled();
      });
    });

    describe('and interval is missing', () => {
      it('then an alert should appear and nothing should be submitted', async () => {
        const { onSubmitMock } = getTestContext();

        await userEvent.clear(screen.getByRole('textbox', { name: 'Interval' }));
        await userEvent.click(screen.getByRole('button', { name: /save/i }));
        expect(screen.getAllByRole('alert')).toHaveLength(1);
        expect(onSubmitMock).not.toHaveBeenCalled();
      });
    });

    describe('and interval is invalid', () => {
      it('then an alert should appear and nothing should be submitted', async () => {
        const { onSubmitMock } = getTestContext();

        const input = screen.getByRole('textbox', { name: 'Interval' });
        await userEvent.clear(input);
        await userEvent.type(input, '30ssdddmm');
        await userEvent.click(screen.getByRole('button', { name: /save/i }));

        expect(await screen.findByRole('alert')).toHaveTextContent(/invalid interval/i);
        expect(onSubmitMock).not.toHaveBeenCalled();
      });
    });
  });

  describe('when items are missing', () => {
    it('then save button is disabled', async () => {
      getTestContext(mockEmptyPlaylist);

      expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
    });
  });

  describe('per-dashboard interval overrides', () => {
    it('always shows the global interval field and a per-row override input', () => {
      getTestContext();

      expect(screen.getByRole('textbox', { name: 'Interval' })).toBeInTheDocument();
      expect(screen.getByRole('textbox', { name: /interval for uid_1/i })).toBeInTheDocument();
    });

    it('renders existing per-item intervals in the row inputs', () => {
      getTestContext(mockPerItemIntervalPlaylist);

      expect(screen.getByRole('textbox', { name: 'Interval' })).toHaveValue('10m');
      expect(screen.getByRole('textbox', { name: /interval for uid_1/i })).toHaveValue('30s');
      expect(screen.getByRole('textbox', { name: /interval for uid_2/i })).toHaveValue('');
    });

    it('submits a per-item interval override and leaves blank rows without one', async () => {
      const { onSubmitMock } = getTestContext();

      await userEvent.type(screen.getByRole('textbox', { name: /interval for uid_1/i }), '30s');
      await userEvent.click(screen.getByRole('button', { name: /save/i }));

      expect(onSubmitMock).toHaveBeenCalledTimes(1);
      expect(onSubmitMock).toHaveBeenCalledWith({
        apiVersion: 'playlist.grafana.app/v1',
        kind: 'Playlist',
        spec: {
          title: 'A test playlist',
          interval: '10m',
          items: [
            { type: 'dashboard_by_uid', value: 'uid_1', interval: '30s' },
            { type: 'dashboard_by_uid', value: 'uid_2' },
            { type: 'dashboard_by_tag', value: 'tag_A' },
          ],
        },
        metadata: {
          name: 'foo',
        },
        status: {},
      });
    });

    it('marks an unparseable per-item interval invalid and disables saving', async () => {
      getTestContext();

      const input = screen.getByRole('textbox', { name: /interval for uid_1/i });
      await userEvent.type(input, 'not-an-interval');

      expect(input).toBeInvalid();
      expect(screen.getByRole('button', { name: /save/i })).toBeDisabled();
    });

    it('shows help for the per-item interval when the input is focused', async () => {
      getTestContext();

      await userEvent.hover(screen.getByRole('textbox', { name: /interval for uid_1/i }));

      expect(await screen.findByText(/dashboard interval, e\.g\./i)).toBeInTheDocument();
    });

    it('describes an invalid per-item interval on the input', async () => {
      getTestContext();

      const input = screen.getByRole('textbox', { name: /interval for uid_1/i });
      await userEvent.type(input, 'bad');

      expect(input).toHaveAccessibleDescription(/invalid interval/i);
    });

    it('does not submit when Enter is pressed with an invalid per-item interval', async () => {
      const { onSubmitMock } = getTestContext();

      // Enter submits even though the disabled button can't be clicked.
      await userEvent.type(screen.getByRole('textbox', { name: /interval for uid_1/i }), 'bad{Enter}');

      expect(onSubmitMock).not.toHaveBeenCalled();
    });

    it('updates the row interval placeholder when the global interval changes', async () => {
      getTestContext();

      await userEvent.clear(screen.getByRole('textbox', { name: 'Interval' }));
      await userEvent.type(screen.getByRole('textbox', { name: 'Interval' }), '42s');

      expect(screen.getByRole('textbox', { name: /interval for uid_1/i })).toHaveAttribute(
        'placeholder',
        'Default (42s)'
      );
    });

    it('keeps a per-item interval with its own row after another row is removed', async () => {
      getTestContext(mockPerItemIntervalPlaylist);

      // uid_1 has 30s, uid_2 is blank. Removing uid_1 must not leave 30s on uid_2's input.
      await deleteItem(rows()[0]);
      await waitFor(() => expect(rows()).toHaveLength(1));

      expect(screen.getByRole('textbox', { name: /interval for uid_2/i })).toHaveValue('');
    });

    it('clearing a per-item interval removes the override', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemIntervalPlaylist);

      await userEvent.clear(screen.getByRole('textbox', { name: /interval for uid_1/i }));
      await userEvent.click(screen.getByRole('button', { name: /save/i }));

      expect(onSubmitMock).toHaveBeenCalledTimes(1);
      expect(onSubmitMock).toHaveBeenCalledWith(
        expect.objectContaining({
          spec: expect.objectContaining({
            interval: '10m',
            items: [
              { type: 'dashboard_by_uid', value: 'uid_1' },
              { type: 'dashboard_by_uid', value: 'uid_2' },
            ],
          }),
        })
      );
    });
  });
  describe('when duplicating a playlist item', () => {
    it('inserts an independent copy with the same options directly below the source item', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);
      const sourceRow = rows()[0];

      await userEvent.click(within(sourceRow).getByRole('button', { name: 'Duplicate playlist item' }));

      expect(rows()).toHaveLength(3);
      expectCorrectRow({ index: 0, type: 'dashboard_by_uid', value: 'uid_1' });
      expectCorrectRow({ index: 1, type: 'dashboard_by_uid', value: 'uid_1' });
      expectCorrectRow({ index: 2, type: 'dashboard_by_uid', value: 'uid_2' });

      const duplicateRow = rows()[1];
      await userEvent.click(within(duplicateRow).getByRole('button', { name: 'Settings' }));
      expect(within(duplicateRow).getByText('Configured')).toBeInTheDocument();

      const duplicateInterval = within(duplicateRow).getByRole('textbox', { name: /interval for uid_1/i });
      expect(duplicateInterval).toHaveValue('30s');
      await userEvent.clear(duplicateInterval);
      await userEvent.type(duplicateInterval, '45s');
      await userEvent.click(screen.getByRole('button', { name: /save/i }));

      expect(onSubmitMock.mock.calls[0][0].spec.items).toEqual([
        {
          type: 'dashboard_by_uid',
          value: 'uid_1',
          interval: '30s',
          dashboardView: { queryString: 'var-host=host1&from=now-6h&to=now' },
        },
        {
          type: 'dashboard_by_uid',
          value: 'uid_1',
          interval: '45s',
          dashboardView: { queryString: 'var-host=host1&from=now-6h&to=now' },
        },
        {
          type: 'dashboard_by_uid',
          value: 'uid_2',
          dashboardView: { queryString: 'var-host=host2' },
        },
      ]);
    });

    it('uses concise tooltips for duplicate and delete while keeping explicit accessible names', async () => {
      getTestContext();
      const row = rows()[0];
      const duplicateButton = within(row).getByRole('button', { name: 'Duplicate playlist item' });
      const deleteButton = within(row).getByRole('button', { name: 'Delete playlist item' });

      await userEvent.hover(duplicateButton);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(/^Duplicate$/);
      await userEvent.unhover(duplicateButton);

      await userEvent.hover(deleteButton);
      expect(await screen.findByRole('tooltip')).toHaveTextContent(/^Delete$/);
    });
  });

  describe('tag groups', () => {
    it.each([false, true])('shows loading before the tag resolves (has matches: %s)', async (hasMatches) => {
      const { pending, release } = holdResponse();
      const hits = hasMatches
        ? [{ name: 'operations-overview', resource: 'dashboards', title: 'Operations overview', tags: ['operations'] }]
        : [];
      server.use(
        http.get(searchRoute, async () => {
          await pending;
          return HttpResponse.json({ totalHits: hits.length, hits });
        })
      );
      const playlist: Playlist = {
        ...mockPlaylist,
        spec: {
          ...mockPlaylist.spec!,
          items: [{ type: 'dashboard_by_tag', value: 'operations' }],
        },
      };
      render(<PlaylistForm onSubmit={jest.fn()} playlist={playlist} />);
      const row = within(rowForTypedItem('dashboard_by_tag', 'operations'));
      await userEvent.click(row.getByRole('button', { name: 'Settings' }));
      expect(row.getByText('Loading matching dashboards…')).toBeInTheDocument();
      expect(row.queryByText('No dashboards currently match this tag.')).not.toBeInTheDocument();
      await userEvent.type(row.getByRole('textbox', { name: 'Interval for operations' }), '45s');
      release();
      if (hasMatches) {
        expect(await row.findByRole('link', { name: 'Operations overview' })).toBeInTheDocument();
        expect(row.getByText('1 dashboard currently matches')).toBeInTheDocument();
      } else {
        expect(await row.findByText('No dashboards currently match this tag.')).toBeInTheDocument();
        expect(row.getByText('0 dashboards currently match')).toBeInTheDocument();
      }
      expect(row.queryByText('Loading matching dashboards…')).not.toBeInTheDocument();
      expect(row.getByRole('textbox', { name: 'Interval for operations' })).toHaveValue('45s');
    });

    it('treats an item added by tag as a dynamic stack with one interval per dashboard', async () => {
      const taggedPlaylist: Playlist = {
        ...mockPlaylist,
        spec: {
          ...mockPlaylist.spec!,
          items: [
            {
              type: 'dashboard_by_tag',
              value: 'operations',
              dashboardView: { queryString: 'var-environment=prod' },
            },
          ],
        },
      };
      const { onSubmitMock } = getTestContext(taggedPlaylist, [
        {
          name: 'operations-overview',
          resource: 'dashboards',
          title: 'Operations overview',
          tags: ['operations'],
        },
        { name: 'service-health', resource: 'dashboards', title: 'Service health', tags: ['operations'] },
      ]);
      const tagRow = rowForTypedItem('dashboard_by_tag', 'operations');

      await userEvent.click(within(tagRow).getByRole('button', { name: 'Settings' }));

      expect(await within(tagRow).findByText('2 dashboards currently match')).toBeInTheDocument();
      expect(within(tagRow).getByText(/updates automatically/i)).toBeInTheDocument();
      expect(within(tagRow).getByRole('link', { name: 'Operations overview' })).toBeInTheDocument();
      expect(within(tagRow).getByRole('link', { name: 'Service health' })).toBeInTheDocument();
      expect(within(tagRow).queryByRole('radio', { name: /paste a link/i })).not.toBeInTheDocument();
      expect(within(tagRow).getByText('Shared custom view')).toBeInTheDocument();
      await userEvent.click(within(tagRow).getByRole('button', { name: 'Clear custom view' }));

      within(tagRow).getByRole('textbox', { name: 'Interval for operations' }).focus();
      await userEvent.paste('45s');
      await userEvent.click(screen.getByRole('button', { name: /save/i }));

      expect(onSubmitMock.mock.calls[0][0].spec.items).toEqual([
        { type: 'dashboard_by_tag', value: 'operations', interval: '45s' },
      ]);
    });
  });

  describe('per-dashboard state', () => {
    it('opens the dashboard title in a new tab with its configured view', async () => {
      getTestContext(mockPerItemOptionsPlaylist, [{ name: 'uid_1', resource: 'dashboards', title: 'Dashboard one' }]);

      const dashboardLink = await within(rowForItem('uid_1')).findByRole('link', { name: 'Dashboard one' });
      expect(dashboardLink).toHaveAttribute('target', '_blank');
      expect(dashboardLink).toHaveAttribute('rel', 'noreferrer');
      const dashboardUrl = new URL(dashboardLink.getAttribute('href') ?? '', window.location.origin);
      expect(dashboardUrl.searchParams.get('var-host')).toBe('host1');
      expect(dashboardUrl.searchParams.get('from')).toBe('now-6h');
      expect(dashboardUrl.searchParams.get('to')).toBe('now');
    });

    it('renders the state stored on each playlist item', async () => {
      getTestContext(mockPerItemOptionsPlaylist);

      await openItemOptions('uid_1');
      await openItemOptions('uid_2');
      expect(within(rowForItem('uid_1')).getByText('Configured')).toBeInTheDocument();
      expect(within(rowForItem('uid_2')).getByText('Configured')).toBeInTheDocument();
    });

    it('summarizes the configured view and confirms before clearing it', async () => {
      getTestContext(mockPerItemOptionsPlaylist);

      await openItemOptions('uid_1');
      await userEvent.hover(within(rowForItem('uid_1')).getByText('Configured'));

      const tooltip = await screen.findByRole('tooltip');
      expect(tooltip).toHaveTextContent('Custom view options');
      expect(tooltip).toHaveTextContent('Time range');
      expect(tooltip).toHaveTextContent('now-6h → now');
      expect(tooltip).toHaveTextContent('Variable: host');
      expect(tooltip).toHaveTextContent('host1');

      await userEvent.unhover(within(rowForItem('uid_1')).getByText('Configured'));
      const configuredStatus = within(rowForItem('uid_1')).getByRole('button', {
        name: 'Show custom view options',
      });
      configuredStatus.focus();
      expect(await screen.findByRole('tooltip')).toHaveTextContent('Custom view options');
      expect(
        within(rowForItem('uid_1')).getByRole('radio', { name: 'Paste a link to this dashboard' })
      ).toBeInTheDocument();
      const clearView = within(rowForItem('uid_1')).getByRole('button', { name: 'Clear custom view' });
      await userEvent.click(clearView);
      expect(within(rowForItem('uid_1')).getByText('Clear custom view?')).toBeInTheDocument();
      await userEvent.click(within(rowForItem('uid_1')).getByRole('button', { name: 'Cancel' }));
      expect(within(rowForItem('uid_1')).getByText('Configured')).toBeInTheDocument();
    });

    it('clears a configured view after confirmation', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);

      await openItemOptions('uid_1');
      await userEvent.click(within(rowForItem('uid_1')).getByRole('button', { name: 'Clear custom view' }));
      await userEvent.click(within(rowForItem('uid_1')).getByRole('button', { name: 'Clear' }));

      expect(within(rowForItem('uid_1')).getByText('Uses dashboard defaults')).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: /save/i }));
      expect(onSubmitMock.mock.calls[0][0].spec.items).toContainEqual({
        type: 'dashboard_by_uid',
        value: 'uid_1',
        interval: '30s',
      });
    });

    it('accepts a copied dashboard URL and stores only its query string', async () => {
      const { onSubmitMock } = getTestContext();

      await openDashboardLinkPaste('uid_1');
      const dashboardState = screen.getByRole('textbox', { name: /dashboard state for uid_1/i });
      dashboardState.focus();
      await userEvent.paste('https://grafana.example.com/d/uid/name?var-host=host1&from=now-6h&to=now');
      await userEvent.click(screen.getByRole('button', { name: 'Apply' }));

      expect(screen.queryByRole('textbox', { name: /dashboard state for uid_1/i })).not.toBeInTheDocument();
      expect(within(rowForItem('uid_1')).getByText('Configured')).toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: /save/i }));

      expect(onSubmitMock).toHaveBeenCalledWith(
        expect.objectContaining({
          spec: expect.objectContaining({
            items: expect.arrayContaining([
              expect.objectContaining({
                value: 'uid_1',
                dashboardView: { queryString: 'var-host=host1&from=now-6h&to=now' },
              }),
            ]),
          }),
        })
      );
    });

    it('rejects a dashboard URL that has no custom state', async () => {
      const { onSubmitMock } = getTestContext();

      await openDashboardLinkPaste('uid_1');
      screen.getByRole('textbox', { name: /dashboard state for uid_1/i }).focus();
      await userEvent.paste('https://grafana.example.com/d/uid/name');
      await userEvent.click(screen.getByRole('button', { name: 'Apply' }));

      expect(screen.getByText('This link has no custom dashboard state')).toBeInTheDocument();
      expect(within(rowForItem('uid_1')).getByText('Uses dashboard defaults')).toBeInTheDocument();
      expect(onSubmitMock).not.toHaveBeenCalled();
    });

    it('blocks Save and form submission until a copied short link has resolved', async () => {
      const { pending, release } = holdResponse();
      server.use(
        http.get('/api/short-urls/short123', async () => {
          await pending;
          return HttpResponse.json({
            uid: 'short123',
            path: 'd/uid/name?var-host=host2&from=now-12h&to=now',
          });
        })
      );
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);

      await openDashboardLinkPaste('uid_1');
      const dashboardState = screen.getByRole('textbox', { name: /dashboard state for uid_1/i });
      dashboardState.focus();
      await userEvent.paste('http://localhost:3000/goto/short123?orgId=1');
      await userEvent.click(screen.getByRole('button', { name: 'Apply' }));

      const save = screen.getByRole('button', { name: 'Save' });
      expect(save).toBeDisabled();
      await act(async () => fireEvent.submit(save.closest('form')!));
      expect(onSubmitMock).not.toHaveBeenCalled();

      release();
      await waitFor(() => expect(save).toBeEnabled());
      await userEvent.click(save);

      expect(onSubmitMock).toHaveBeenCalledWith(
        expect.objectContaining({
          spec: expect.objectContaining({
            items: expect.arrayContaining([
              expect.objectContaining({
                value: 'uid_1',
                dashboardView: { queryString: 'var-host=host2&from=now-12h&to=now' },
              }),
            ]),
          }),
        })
      );
    });

    it.each([
      [
        'a short link without query state',
        () => HttpResponse.json({ path: 'd/uid/name' }),
        'This link has no custom dashboard state',
      ],
      [
        'a failed short link',
        () => HttpResponse.json({}, { status: 404 }),
        'Could not resolve this short link. Paste the full dashboard URL instead.',
      ],
    ] as const)('keeps the saved view after applying %s', async (_description, response, error) => {
      server.use(http.get('/api/short-urls/invalid', response));
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);
      await openDashboardLinkPaste('uid_1');
      await userEvent.type(screen.getByRole('textbox', { name: /dashboard state for uid_1/i }), '/goto/invalid');
      await userEvent.click(screen.getByRole('button', { name: 'Apply' }));
      expect(await screen.findByText(error)).toBeInTheDocument();

      await userEvent.click(screen.getByRole('button', { name: 'Save' }));
      expect(onSubmitMock.mock.calls[0][0].spec.items[0].dashboardView).toEqual({
        queryString: 'var-host=host1&from=now-6h&to=now',
      });
    });

    it.each(['canceling', 'replacing'] as const)(
      'unblocks Save after %s a pending short link and ignores its response',
      async (action) => {
        const { pending, release } = holdResponse();
        server.use(
          http.get('/api/short-urls/pending', async () => {
            await pending;
            return HttpResponse.json({ path: 'd/uid/name?var-host=late' });
          })
        );
        const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);
        const get = jest.spyOn(backendSrv, 'get');
        await openDashboardLinkPaste('uid_1');
        const input = screen.getByRole('textbox', { name: /dashboard state for uid_1/i });
        await userEvent.type(input, '/goto/pending');
        await userEvent.click(screen.getByRole('button', { name: 'Apply' }));
        const request = get.mock.results[get.mock.calls.findIndex(([url]) => url === '/api/short-urls/pending')].value;
        const save = screen.getByRole('button', { name: 'Save' });
        expect(save).toBeDisabled();

        if (action === 'canceling') {
          await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
        } else {
          await userEvent.clear(input);
          await userEvent.type(input, 'd/uid/name?var-host=replacement');
          await userEvent.click(screen.getByRole('button', { name: 'Apply' }));
        }
        expect(save).toBeEnabled();
        await act(async () => {
          release();
          await request;
        });
        get.mockRestore();

        await userEvent.click(save);
        expect(onSubmitMock.mock.calls[0][0].spec.items[0].dashboardView).toEqual({
          queryString: action === 'canceling' ? 'var-host=host1&from=now-6h&to=now' : 'var-host=replacement',
        });
      }
    );

    it('can cancel pasting a link without changing the configured view', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);

      await openDashboardLinkPaste('uid_1');
      screen.getByRole('textbox', { name: /dashboard state for uid_1/i }).focus();
      await userEvent.paste('https://grafana.example.com/d/uid/name?var-host=replacement');
      await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));

      expect(screen.queryByRole('textbox', { name: /dashboard state for uid_1/i })).not.toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: /save/i }));
      expect(onSubmitMock).toHaveBeenCalledWith(
        expect.objectContaining({
          spec: expect.objectContaining({
            items: expect.arrayContaining([
              expect.objectContaining({
                value: 'uid_1',
                dashboardView: { queryString: 'var-host=host1&from=now-6h&to=now' },
              }),
            ]),
          }),
        })
      );
    });

    it('cancels pasting a link with Escape without changing the configured view', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);

      await openDashboardLinkPaste('uid_1');
      screen.getByRole('textbox', { name: /dashboard state for uid_1/i }).focus();
      await userEvent.paste('https://grafana.example.com/d/uid/name?var-host=replacement');
      await userEvent.keyboard('{Escape}');

      expect(screen.queryByRole('textbox', { name: /dashboard state for uid_1/i })).not.toBeInTheDocument();
      await userEvent.click(screen.getByRole('button', { name: /save/i }));
      expect(onSubmitMock.mock.calls[0][0].spec.items).toContainEqual(
        expect.objectContaining({
          value: 'uid_1',
          dashboardView: { queryString: 'var-host=host1&from=now-6h&to=now' },
        })
      );
    });

    it('describes a partial custom time range using dashboard defaults', async () => {
      const playlist: Playlist = {
        ...mockPlaylist,
        spec: {
          ...mockPlaylist.spec!,
          items: [{ type: 'dashboard_by_uid', value: 'uid_1', dashboardView: { queryString: 'from=now-6h' } }],
        },
      };
      getTestContext(playlist);

      await openItemOptions('uid_1');
      await userEvent.hover(within(rowForItem('uid_1')).getByText('Configured'));

      expect(await screen.findByRole('tooltip')).toHaveTextContent('now-6h → Dashboard default');
    });

    it('applies a custom view configured on the dashboard', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist, [
        { name: 'uid_1', resource: 'dashboards', title: 'Dashboard one' },
      ]);

      await openItemOptions('uid_1');
      const configureLink = await screen.findByRole('link', { name: 'Configure' });
      await waitFor(() => expect(configureLink).not.toHaveAttribute('aria-disabled', 'true'));

      const configureUrl = configureLink.getAttribute('href') ?? '';
      const configureSearchParams = new URL(configureUrl, window.location.origin).searchParams;
      const token = configureSearchParams.get(PLAYLIST_CUSTOM_VIEW_TOKEN_PARAM);
      expect(token).toBeTruthy();
      expect(configureSearchParams.get(PLAYLIST_CUSTOM_VIEW_TITLE_PARAM)).toBe('A test playlist');
      expect(configureSearchParams.get('var-host')).toBe('host1');
      expect(configureSearchParams.get('from')).toBe('now-6h');
      expect(configureSearchParams.get('to')).toBe('now');
      await userEvent.click(configureLink);
      const channel = mockBroadcastChannels[0];
      expect(channel?.name).toContain(token);
      channel?.onmessage?.(
        new MessageEvent('message', {
          data: {
            type: PLAYLIST_CUSTOM_VIEW_MESSAGE,
            token,
            queryString: `var-host=host3&from=now-3h&to=now&${PLAYLIST_CUSTOM_VIEW_TOKEN_PARAM}=temporary`,
          },
        })
      );

      await waitFor(() => expect(within(rowForItem('uid_1')).getByText('Configured')).toBeInTheDocument());
      await userEvent.click(screen.getByRole('button', { name: /save/i }));
      expect(onSubmitMock).toHaveBeenCalledWith(
        expect.objectContaining({
          spec: expect.objectContaining({
            items: expect.arrayContaining([
              expect.objectContaining({
                value: 'uid_1',
                dashboardView: { queryString: 'var-host=host3&from=now-3h&to=now' },
              }),
            ]),
          }),
        })
      );
    });

    it('keeps parameters attached to the correct item when another row is removed', async () => {
      const { onSubmitMock } = getTestContext(mockPerItemOptionsPlaylist);

      await deleteItem(rows()[0]);
      await waitFor(() => expect(rows()).toHaveLength(1));

      await userEvent.click(screen.getByRole('button', { name: /save/i }));
      expect(onSubmitMock).toHaveBeenCalledWith(
        expect.objectContaining({
          spec: expect.objectContaining({
            items: [expect.objectContaining({ value: 'uid_2', dashboardView: { queryString: 'var-host=host2' } })],
          }),
        })
      );
    });

    it('does not apply a late short-link response to a different duplicate row', async () => {
      let resolveShortLink = () => {};
      const shortLinkResponse = new Promise<void>((resolve) => {
        resolveShortLink = resolve;
      });
      server.use(
        http.get('/api/short-urls/duplicate-race', async () => {
          await shortLinkResponse;
          return HttpResponse.json({ path: '/d/uid_1/name?var-host=late-response' });
        })
      );
      const duplicatePlaylist: Playlist = {
        ...mockPlaylist,
        spec: {
          ...mockPlaylist.spec!,
          items: [
            { type: 'dashboard_by_uid', value: 'uid_1' },
            {
              type: 'dashboard_by_uid',
              value: 'uid_1',
              dashboardView: { queryString: 'var-host=second-row' },
            },
          ],
        },
      };
      const { onSubmitMock } = getTestContext(duplicatePlaylist);
      const firstRow = rows()[0];

      await userEvent.click(within(firstRow).getByRole('button', { name: 'Settings' }));
      await userEvent.click(within(firstRow).getByRole('radio', { name: 'Paste a link to this dashboard' }));
      within(firstRow)
        .getByRole('textbox', { name: /dashboard state for uid_1/i })
        .focus();
      await userEvent.paste('/goto/duplicate-race');
      await userEvent.click(within(firstRow).getByRole('button', { name: 'Apply' }));
      const save = screen.getByRole('button', { name: 'Save' });
      expect(save).toBeDisabled();
      await deleteItem(firstRow);
      expect(save).toBeEnabled();
      resolveShortLink();

      await waitFor(() => expect(rows()).toHaveLength(1));
      await userEvent.click(save);
      expect(onSubmitMock.mock.calls[0][0].spec.items).toEqual([
        {
          type: 'dashboard_by_uid',
          value: 'uid_1',
          dashboardView: { queryString: 'var-host=second-row' },
        },
      ]);
    });
  });
});

interface ExpectCorrectRowArgs {
  index: number;
  type: 'dashboard_by_tag' | 'dashboard_by_uid';
  value: string;
}

function expectCorrectRow({ index, type, value }: ExpectCorrectRowArgs) {
  const row = within(rows()[index]);
  const cell = `Playlist item, ${type}, ${value}`;
  const regex = new RegExp(cell, 'i');
  expect(row.getByRole('cell', { name: regex })).toBeInTheDocument();
}
