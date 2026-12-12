import { type Location } from 'history';
import { pickBy } from 'lodash';

import { locationUtil, urlUtil } from '@grafana/data';
import { locationService } from '@grafana/runtime';
import { StateManagerBase } from 'app/core/services/StateManagerBase';

import { type Playlist } from '../../api/clients/playlist/v1';

import {
  loadDashboards,
  normalizeDashboardViewQueryString,
  parseIntervalMs,
  PLAYLIST_RUNTIME_QUERY_PARAMS,
} from './utils';

const DEFAULT_INTERVAL_MS = 5 * 60 * 1000;

export interface PlaylistSrvState {
  isPlaying: boolean;
}

interface PlaylistEntry {
  url: string;
  interval: number;
  queryString?: string;
}

export class PlaylistSrv extends StateManagerBase<PlaylistSrvState> {
  private nextTimeoutId: ReturnType<typeof setTimeout> | undefined;
  private entries: PlaylistEntry[] = [];
  private index = 0;
  private navigationId = 0;
  declare private startUrl: string;
  private numberOfLoops = 0;
  declare private validPlaylistUrl: string;
  private locationListenerUnsub?: () => void;

  public constructor() {
    super({ isPlaying: false });

    this.locationUpdated = this.locationUpdated.bind(this);
  }

  private navigateToDashboard(replaceHistoryEntry = false) {
    const entry = this.entries[this.index];
    const queryParams = locationService.getSearchObject();
    const filteredParams = pickBy(queryParams, (value: unknown, key: string) => PLAYLIST_RUNTIME_QUERY_PARAMS.has(key));
    const strippedUrl = locationUtil.stripBaseFromUrl(entry.url);
    const queryStart = strippedUrl.indexOf('?');
    const nextDashboardUrl = queryStart === -1 ? strippedUrl : strippedUrl.slice(0, queryStart);
    const dashboardParams = queryStart === -1 ? {} : urlUtil.parseKeyValue(strippedUrl.slice(queryStart + 1));

    this.index++;
    this.validPlaylistUrl = nextDashboardUrl;
    this.nextTimeoutId = setTimeout(() => this.next(), entry.interval);

    const destination = {
      pathname: nextDashboardUrl,
      search: urlUtil.toUrlParams({
        ...dashboardParams,
        ...urlUtil.parseKeyValue(normalizeDashboardViewQueryString(entry.queryString) ?? ''),
        ...filteredParams,
      }),
      state: { playlistNavigationId: ++this.navigationId },
    };

    // When starting the playlist from the PlaylistStartPage component using the playlist URL, we want to replace the
    // history entry to support the back button
    // When starting the playlist from the playlist modal, we want to push a new history entry
    if (replaceHistoryEntry) {
      locationService.getHistory().replace(destination);
    } else {
      locationService.push(destination);
    }
  }

  next() {
    clearTimeout(this.nextTimeoutId);

    const playedAllDashboards = this.index > this.entries.length - 1;
    if (playedAllDashboards) {
      this.numberOfLoops++;

      // This does full reload of the playlist to keep memory in check due to existing leaks but at the same time
      // we do not want page to flicker after each full loop.
      if (this.numberOfLoops >= 3) {
        window.location.href = this.startUrl;
        return;
      }
      this.index = 0;
    }

    this.navigateToDashboard();
  }

  prev() {
    this.index = Math.max(this.index - 2, 0);
    this.next();
  }

  // Detect url changes not caused by playlist srv and stop playlist
  locationUpdated(location: Location) {
    if (location.pathname !== this.validPlaylistUrl) {
      this.stop();
    }
  }

  async start(playlist: Playlist) {
    // Capture before awaiting: the user may navigate while dashboards load. Mid-playback the page shows
    // a dashboard, so keep the URL the run started from.
    const startUrl = this.state.isPlaying ? this.startUrl : window.location.href;

    // Do the async work before touching instance state: PlaylistStartPage calls start() during render,
    // so overlapping calls must not interleave.
    if (!playlist.spec?.items?.length) {
      // alert
      return;
    }

    // Deliberately lenient (saved playlists like "1h " must keep playing as before); only the form is strict.
    const globalInterval = parseIntervalMs(playlist.spec.interval) ?? DEFAULT_INTERVAL_MS;

    const items = await loadDashboards(playlist.spec.items);

    const entries: PlaylistEntry[] = [];
    for (const item of items) {
      if (item.dashboards) {
        // A tag item can expand to several dashboards; they all share its interval.
        const interval = parseIntervalMs(item.interval) ?? globalInterval;
        for (const dash of item.dashboards) {
          entries.push({ url: dash.url, interval, queryString: item.dashboardView?.queryString });
        }
      }
    }

    if (!entries.length) {
      // alert... not found, etc
      return;
    }

    // No awaits from here on, so the later of two overlapping start() calls cleanly replaces the earlier.
    this.clearPlaybackListeners();
    this.startUrl = startUrl;
    this.index = 0;
    this.entries = entries;
    this.setState({ isPlaying: true });
    this.locationListenerUnsub = locationService.getHistory().listen(this.locationUpdated);

    // Replace current history entry with first dashboard instead of pushing
    // this is to avoid the back button to go back to the playlist start page which causes a redirection
    this.navigateToDashboard(true);
  }

  private clearPlaybackListeners() {
    this.locationListenerUnsub?.();
    clearTimeout(this.nextTimeoutId);
  }

  stop() {
    if (!this.state.isPlaying) {
      return;
    }

    this.index = 0;
    this.setState({ isPlaying: false });

    this.clearPlaybackListeners();

    if (locationService.getSearchObject().kiosk) {
      locationService.partial({ kiosk: null });
    }
  }
}

export const playlistSrv = new PlaylistSrv();
