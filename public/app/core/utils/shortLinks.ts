import { memoizeOne } from 'memoize-one';

import { type AbsoluteTimeRange, type LogRowModel, LogsSortOrder, type UrlQueryMap } from '@grafana/data';
import { t } from '@grafana/i18n';
import { config, locationService } from '@grafana/runtime';
import { sceneGraph, type SceneTimeRangeLike, type VizPanel } from '@grafana/scenes';
import { copyTextToClipboard } from '@grafana/ui';
import { shortURLAPIv1beta1 } from 'app/api/clients/shorturl/v1beta1';
import { createErrorNotification, createSuccessNotification } from 'app/core/copy/appNotification';
import { type DashboardScene } from 'app/features/dashboard-scene/scene/DashboardScene';
import { getDashboardUrl } from 'app/features/dashboard-scene/utils/getDashboardUrl';
import { dispatch } from 'app/store/store';

import { type ShortURL } from '../../../../apps/shorturl/plugin/src/generated/shorturl/v1beta1/shorturl_object_gen';
import { extractErrorMessage } from '../../api/utils';
import { type ShareLinkConfiguration } from '../../features/dashboard-scene/sharing/ShareButton/utils';
import { notifyApp } from '../reducers/appNotification';

import { isOnPrem } from './isOnPrem';

function buildHostUrl() {
  return `${window.location.protocol}//${window.location.host}${config.appSubUrl}`;
}

export function buildShortUrl(k8sShortUrl: ShortURL) {
  const key = k8sShortUrl.metadata.name;
  const hostUrl = buildHostUrl();
  // The resource namespace is not the org ID — it is `default`, `org-<id>` or
  // `stacks-<id>`. On-prem is multi-org, so carry the current user's org ID in
  // the query param; Cloud doesn't support multi-org, so the param would just
  // be noise (`orgId=1`) and is omitted.
  if (isOnPrem()) {
    const orgId = config.bootData.user.orgId;
    return `${hostUrl}/goto/${key}?orgId=${orgId}`;
  }
  return `${hostUrl}/goto/${key}`;
}

function getRelativeURLPath(url: string) {
  let path = url.replace(buildHostUrl(), '');
  return path.startsWith('/') ? path.substring(1, path.length) : path;
}

// Memoized API call, to not re-execute the same request multiple times
export const createShortLink = memoizeOne(async (path: string): Promise<string> => {
  try {
    // Use RTK API - it handles caching/failures/retries automatically
    const result = await dispatch(
      shortURLAPIv1beta1.endpoints.createShortUrl.initiate({
        shortUrl: {
          apiVersion: 'shorturl.grafana.app/v1beta1',
          kind: 'ShortURL',
          metadata: {},
          spec: {
            path: getRelativeURLPath(path),
          },
        },
      })
    );

    if ('data' in result && result.data) {
      return buildShortUrl(result.data);
    }

    if ('error' in result) {
      const errorMessage = extractErrorMessage(result.error);
      throw new Error(errorMessage || 'Failed to create short URL');
    }

    throw new Error('Failed to create short URL');
  } catch (err) {
    console.error('Error when creating shortened link: ', err);
    dispatch(notifyApp(createErrorNotification('Error generating shortened link')));
    createShortLink.clear();
    throw err; // Re-throw so callers know it failed
  }
});

export const createAndCopyShortLink = async (path: string) => {
  try {
    await copyTextToClipboard(createShortLink(path));
    dispatch(notifyApp(createSuccessNotification('Shortened link copied to clipboard')));
  } catch (error) {
    // createShortLink already handles error notifications, just log
    console.error('Error in createAndCopyShortLink:', error);
  }
};

export const createAndCopyShareDashboardLink = async (
  dashboard: DashboardScene,
  opts: ShareLinkConfiguration,
  panel?: VizPanel
) => {
  const shareUrl = createDashboardShareUrl(dashboard, opts, panel);
  if (opts.useShortUrl) {
    return await createAndCopyShortLink(shareUrl);
  } else {
    try {
      await copyTextToClipboard(shareUrl);
      dispatch(notifyApp(createSuccessNotification(t('link.share.copy-to-clipboard', 'Link copied to clipboard'))));
    } catch (error) {
      console.error('Error in createAndCopyShareDashboardLink:', error);
    }
  }
};

export const createDashboardShareUrl = (dashboard: DashboardScene, opts: ShareLinkConfiguration, panel?: VizPanel) => {
  const location = locationService.getLocation();
  const timeRange = sceneGraph.getTimeRange(panel ?? dashboard);

  const urlParamsUpdate = getShareUrlParams(opts, timeRange, panel);

  const isSnapshot = dashboard.state.meta.isSnapshot;

  return getDashboardUrl({
    uid: isSnapshot ? (dashboard.state.meta.snapshotKey ?? dashboard.state.uid) : dashboard.state.uid,
    slug: isSnapshot ? undefined : dashboard.state.meta.slug,
    currentQueryParams: location.search,
    updateQuery: urlParamsUpdate,
    absolute: !opts.useShortUrl,
    isSnapshot,
  });
};

export const getShareUrlParams = (
  opts: { useAbsoluteTimeRange: boolean; theme: string },
  timeRange: SceneTimeRangeLike,
  panel?: VizPanel
) => {
  const urlParamsUpdate: UrlQueryMap = {};

  if (panel) {
    urlParamsUpdate.viewPanel = panel.getPathId();
  }

  if (opts.useAbsoluteTimeRange) {
    urlParamsUpdate.from = timeRange.state.value.from.toISOString();
    urlParamsUpdate.to = timeRange.state.value.to.toISOString();
  }

  if (opts.theme !== 'current') {
    urlParamsUpdate.theme = opts.theme;
  }

  return urlParamsUpdate;
};

// The log that is displayed right before `row`: the closest newer log when sorting by newest first, the closest older one otherwise.
function getPreviousLog(row: LogRowModel, allLogs: LogRowModel[], sortOrder: LogsSortOrder): LogRowModel | null {
  const descending = sortOrder === LogsSortOrder.Descending;
  let previous: LogRowModel | null = null;

  for (const log of allLogs) {
    if (log.uid === row.uid) {
      continue;
    }
    const isBefore = descending ? log.timeEpochMs > row.timeEpochMs : log.timeEpochMs < row.timeEpochMs;
    const isCloser =
      !previous || (descending ? log.timeEpochMs < previous.timeEpochMs : log.timeEpochMs > previous.timeEpochMs);
    if (isBefore && isCloser) {
      previous = log;
    }
  }

  return previous;
}

export function getLogsPermalinkRange(
  row: LogRowModel,
  rows: LogRowModel[],
  absoluteRange: AbsoluteTimeRange,
  sortOrder = LogsSortOrder.Descending
) {
  // With infinite scrolling, the time range of the log line can be after the absolute range or beyond the request line limit, so we need to adjust
  // Look for the previous sibling log, and use its timestamp
  const allLogs = rows.filter((logRow) => logRow.dataFrame.refId === row.dataFrame.refId);
  const prevLog = getPreviousLog(row, allLogs, sortOrder);

  if (sortOrder === LogsSortOrder.Ascending) {
    // The query goes forward from `from`, so the range has to start at the previous log instead.
    // The log can also be after the end of the range when scrolling into the future, so the end is extended to include it.
    return {
      from: new Date(prevLog ? prevLog.timeEpochMs : Math.min(absoluteRange.from, row.timeEpochMs - 1)).toISOString(),
      to: new Date(Math.max(absoluteRange.to, row.timeEpochMs + 1)).toISOString(),
    };
  }

  if (row.timeEpochMs > absoluteRange.to && !prevLog) {
    // Because there's no sibling and the current `to` is oldest than the log, we have no reference we can use for the interval
    // This only happens when you scroll into the future and you want to share the first log of the list
    return {
      from: new Date(absoluteRange.from).toISOString(),
      // Slide 1ms otherwise it's very likely to be omitted in the results
      to: new Date(row.timeEpochMs + 1).toISOString(),
    };
  }

  return {
    from: new Date(absoluteRange.from).toISOString(),
    to: new Date(prevLog ? prevLog.timeEpochMs : absoluteRange.to).toISOString(),
  };
}
