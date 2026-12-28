import { type CurrentUserDTO, type LogRowModel, LogsSortOrder } from '@grafana/data';
import { config, locationService } from '@grafana/runtime';
import { SceneTimeRange } from '@grafana/scenes';
import { DashboardScene } from 'app/features/dashboard-scene/scene/DashboardScene';
import { createLogRow } from 'app/features/logs/components/mocks/logRow';

import { type ShortURL } from '../../../../apps/shorturl/plugin/src/generated/shorturl/v1beta1/shorturl_object_gen';
import { defaultSpec } from '../../../../apps/shorturl/plugin/src/generated/shorturl/v1beta1/types.spec.gen';
import { defaultStatus } from '../../../../apps/shorturl/plugin/src/generated/shorturl/v1beta1/types.status.gen';

import {
  createShortLink,
  createAndCopyShortLink,
  createDashboardShareUrl,
  getLogsPermalinkRange,
  buildShortUrl,
} from './shortLinks';

jest.mock('app/store/store', () => ({
  dispatch: jest.fn((action) => {
    // Return the mocked result directly
    return Promise.resolve({
      data: {
        metadata: {
          name: 'bewyw48durgu8d',
          namespace: '1',
        },
      },
    });
  }),
}));

beforeEach(() => {
  Object.assign(navigator, {
    clipboard: {
      write: jest.fn().mockResolvedValue(undefined),
      writeText: jest.fn().mockResolvedValue(undefined),
    },
  });

  document.execCommand = jest.fn().mockReturnValue(true);

  // `createShortLink` builds the returned URL from `window.location` + `appSubUrl`, so
  // both need to be deterministic here rather than inherited from jsdom or another test.
  Object.defineProperty(window, 'location', {
    value: { protocol: 'https:', host: 'www.test.grafana.com' },
    writable: true,
  });
  config.appSubUrl = '';

  // Set the base org id via `jest.replaceProperty` on `config.bootData.user`
  // (auto-restored after each test). We spread the existing user so any other
  // members other tests may rely on are preserved, then override orgId — and we
  // never mutate the shared `config` in place.
  jest.replaceProperty(config.bootData, 'user', { ...config.bootData.user, orgId: 1 } as CurrentUserDTO);

  // clear memoizeOne function
  if ('clear' in createShortLink) {
    (createShortLink as { clear: () => void }).clear();
  }

  // Clear any caches between tests
  jest.clearAllMocks();
});

describe('createShortLink', () => {
  it('returns the /goto URL for the ShortURL created via the k8s API', async () => {
    const shortUrl = await createShortLink('d/edhmipji89b0gb/welcome?orgId=1&from=now-6h&to=now&timezone=browser');
    expect(shortUrl).toBe('https://www.test.grafana.com/goto/bewyw48durgu8d?orgId=1');
  });
});

describe('createShortLink retries after failure', () => {
  it('retries after k8s API failure instead of returning cached rejection', async () => {
    jest.spyOn(console, 'error').mockImplementation();

    const { dispatch } = require('app/store/store');
    // dispatch is called for: 1) initiate (fail), 2) notifyApp (error), 3) initiate (success)
    dispatch
      .mockResolvedValueOnce({ error: { status: 504, data: { message: 'gateway timeout' } } })
      .mockReturnValueOnce(undefined) // notifyApp error notification
      .mockResolvedValueOnce({
        data: {
          metadata: { name: 'retried123', namespace: '1' },
        },
      });

    const path = 'd/test/dashboard?orgId=1';

    // First call should fail
    await expect(createShortLink(path)).rejects.toThrow();

    // Second call with same path should retry, not return cached rejection
    const result = await createShortLink(path);
    expect(result).toBe('https://www.test.grafana.com/goto/retried123?orgId=1');
  });
});

describe('createAndCopyShortLink', () => {
  it('copies short link to clipboard via document.execCommand when navigator.clipboard is undefined', async () => {
    Object.assign(navigator, {
      clipboard: {
        write: undefined,
      },
    });
    document.execCommand = jest.fn().mockReturnValue(true);
    await createAndCopyShortLink('www.test.grafana.com');
    expect(document.execCommand).toHaveBeenCalledWith('copy');
  });

  it('copies short link to clipboard via navigator.clipboard.writeText when ClipboardItem is undefined', async () => {
    window.isSecureContext = true;
    await createAndCopyShortLink('d/edhmipji89b0gb/welcome?orgId=1&from=now-6h&to=now&timezone=browser');
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(
      'https://www.test.grafana.com/goto/bewyw48durgu8d?orgId=1'
    );
  });

  it('copies short link to clipboard via navigator.clipboard.write and ClipboardItem when it is defined', async () => {
    global.ClipboardItem = jest.fn().mockImplementation(() => ({
      type: 'text/plain',
      size: 0,
      slice: jest.fn(),
      supports: jest.fn().mockReturnValue(true),
      // eslint-disable-next-line
    })) as any;
    await createAndCopyShortLink('d/edhmipji89b0gb/welcome?orgId=1&from=now-6h&to=now&timezone=browser');
    expect(navigator.clipboard.write).toHaveBeenCalled();
  });
});

describe('buildShortUrl', () => {
  // Mock window.location
  const mockLocation = {
    protocol: 'https:',
    host: 'grafana.example.com',
  };

  beforeEach(() => {
    Object.defineProperty(window, 'location', {
      value: mockLocation,
      writable: true,
    });
    config.appSubUrl = '';
    // On-prem by default (namespace not `stacks-*`), so orgId is carried.
    jest.replaceProperty(config, 'namespace', 'org-1');
  });

  it('uses the current org ID rather than the resource namespace', () => {
    jest.replaceProperty(config.bootData, 'user', { ...config.bootData.user, orgId: 5 } as CurrentUserDTO);

    const shortUrl: ShortURL = {
      kind: 'ShortURL',
      apiVersion: 'shorturl.grafana.app/v1beta1',
      metadata: {
        name: 'abc123def',
        namespace: 'org-5',
      },
      spec: defaultSpec(),
      status: defaultStatus(),
    };

    const result = buildShortUrl(shortUrl);
    expect(result).toBe('https://grafana.example.com/goto/abc123def?orgId=5');
  });

  it('omits orgId on Cloud (no multi-org)', () => {
    // Cloud instances use a `stacks-*` namespace and don't support multi-org,
    // so the orgId query param would be pure noise.
    jest.replaceProperty(config, 'namespace', 'stacks-42');
    jest.replaceProperty(config.bootData, 'user', { ...config.bootData.user, orgId: 1 } as CurrentUserDTO);

    const shortUrl: ShortURL = {
      kind: 'ShortURL',
      apiVersion: 'shorturl.grafana.app/v1beta1',
      metadata: {
        name: 'cloud-shortlink',
        namespace: 'stacks-42',
      },
      spec: defaultSpec(),
      status: defaultStatus(),
    };

    const result = buildShortUrl(shortUrl);
    expect(result).toBe('https://grafana.example.com/goto/cloud-shortlink');
  });

  it('builds short URL with appSubUrl configured', () => {
    config.appSubUrl = '/grafana';
    jest.replaceProperty(config.bootData, 'user', { ...config.bootData.user, orgId: 1 } as CurrentUserDTO);

    const shortUrl: ShortURL = {
      kind: 'ShortURL',
      apiVersion: 'shorturl.grafana.app/v1beta1',
      metadata: {
        name: 'xyz789',
        namespace: 'default',
      },
      spec: defaultSpec(),
      status: defaultStatus(),
    };

    const result = buildShortUrl(shortUrl);
    expect(result).toBe('https://grafana.example.com/grafana/goto/xyz789?orgId=1');
  });
});

describe('createDashboardShareUrl', () => {
  const opts = { useAbsoluteTimeRange: false, theme: 'current', useShortUrl: true };

  it('uses snapshotKey as the URL identifier for snapshot dashboards', () => {
    locationService.push('/dashboard/snapshot/the-real-snapshot-key?orgId=1');

    const dashboard = new DashboardScene({
      uid: 'original-dashboard-uid',
      meta: { isSnapshot: true, snapshotKey: 'the-real-snapshot-key' },
      $timeRange: new SceneTimeRange({}),
    });

    const url = createDashboardShareUrl(dashboard, opts);

    expect(url).toContain('/dashboard/snapshot/the-real-snapshot-key');
    expect(url).not.toContain('original-dashboard-uid');
  });

  it('does not append slug to snapshot URLs', () => {
    locationService.push('/dashboard/snapshot/the-real-snapshot-key?orgId=1');

    const dashboard = new DashboardScene({
      uid: 'original-dashboard-uid',
      meta: { isSnapshot: true, snapshotKey: 'the-real-snapshot-key', slug: 'some-slug' },
      $timeRange: new SceneTimeRange({}),
    });

    const url = createDashboardShareUrl(dashboard, opts);

    expect(url).toBe('/dashboard/snapshot/the-real-snapshot-key?orgId=1');
  });

  it('falls back to uid if snapshotKey is missing', () => {
    locationService.push('/dashboard/snapshot/some-key?orgId=1');

    const dashboard = new DashboardScene({
      uid: 'original-dashboard-uid',
      meta: { isSnapshot: true },
      $timeRange: new SceneTimeRange({}),
    });

    const url = createDashboardShareUrl(dashboard, opts);

    expect(url).toBe('/dashboard/snapshot/original-dashboard-uid?orgId=1');
  });

  it('uses uid and slug for regular dashboards', () => {
    locationService.push('/d/original-dashboard-uid/my-dashboard?orgId=1');

    const dashboard = new DashboardScene({
      uid: 'original-dashboard-uid',
      meta: { isSnapshot: false, slug: 'my-dashboard' },
      $timeRange: new SceneTimeRange({}),
    });

    const url = createDashboardShareUrl(dashboard, opts);

    expect(url).toBe('/d/original-dashboard-uid/my-dashboard?orgId=1');
  });
});

describe('getLogsPermalinkRange', () => {
  let row: LogRowModel, rows: LogRowModel[];
  beforeEach(() => {
    row = createLogRow({
      uid: 'row',
      timeEpochMs: 1111112222222,
    });
    rows = [
      createLogRow({
        uid: 'previous',
        timeEpochMs: 1111113333333,
      }),
      row,
    ];
  });

  describe('when sorting by oldest first', () => {
    const range = {
      from: 1111111111111,
      to: 1111114444444,
    };

    it('starts the range at the previous log line', () => {
      const older = createLogRow({ uid: 'older', timeEpochMs: 1111111555555 });
      // The rows are not necessarily in display order
      const rows = [row, createLogRow({ uid: 'newer', timeEpochMs: 1111113333333 }), older];

      expect(getLogsPermalinkRange({ ...row }, rows, range, LogsSortOrder.Ascending)).toEqual({
        from: '2005-03-18T02:05:55.555Z',
        to: '2005-03-18T02:54:04.444Z',
      });
    });

    it('keeps the range start when there is no previous log line', () => {
      expect(getLogsPermalinkRange(row, [row], range, LogsSortOrder.Ascending)).toEqual({
        from: '2005-03-18T01:58:31.111Z',
        to: '2005-03-18T02:54:04.444Z',
      });
    });

    it('extends the range end when the log line is after the range', () => {
      const late = createLogRow({ uid: 'late', timeEpochMs: 1111115555555 });

      // `rows` holds a log line before it, so the range start is that one's
      expect(getLogsPermalinkRange(late, [...rows, late], range, LogsSortOrder.Ascending)).toEqual({
        from: '2005-03-18T02:35:33.333Z',
        to: '2005-03-18T03:12:35.556Z',
      });
    });

    it('slides the range start when the log line is before the range and there is no previous log line', () => {
      expect(
        getLogsPermalinkRange(row, [row], { from: 1111112222223, to: 1111114444444 }, LogsSortOrder.Ascending)
      ).toEqual({
        from: '2005-03-18T02:17:02.221Z',
        to: '2005-03-18T02:54:04.444Z',
      });
    });
  });

  it('finds the previous log line when the row is a copy of the one in the list', () => {
    const range = {
      from: 1111111111111,
      to: 1111114444444,
    };
    expect(getLogsPermalinkRange({ ...row }, rows, range)).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:35:33.333Z',
    });
  });

  it('returns the range relative to the previous log line', () => {
    const range = {
      from: 1111111111111,
      to: 1111114444444,
    };
    expect(getLogsPermalinkRange(row, rows, range)).toEqual({
      from: '2005-03-18T01:58:31.111Z',
      to: '2005-03-18T02:35:33.333Z',
    });
  });

  it('returns the range relative to the previous log line', () => {
    const range = {
      from: 1111111111110,
      to: 1111111111111,
    };
    expect(getLogsPermalinkRange(row, [row], range)).toEqual({
      from: '2005-03-18T01:58:31.110Z',
      to: '2005-03-18T02:17:02.223Z',
    });
  });
});
