import { type Action } from '@reduxjs/toolkit';
import { isEqual, mapValues, omit } from 'lodash';
import { type MutableRefObject } from 'react';

import { type ExploreUrlState, type UrlQueryMap, type UrlQueryValue } from '@grafana/data';
import { type LocationService } from '@grafana/runtime';
import { changeDatasource } from 'app/features/explore/state/datasource';
import { changeCompactModeAction, changePanelsStateAction } from 'app/features/explore/state/explorePane';
import { splitClose, splitOpen } from 'app/features/explore/state/main';
import { runQueries } from 'app/features/explore/state/query';
import { changeRangeAction } from 'app/features/explore/state/time';
import { type ExploreState } from 'app/types/explore';

import { getUrlStateFromPaneState } from '../external.utils';
import { type InitState } from '../internal.utils';

/*
We want to update the URL when:
 - a pane is opened or closed
 - a query is run
 - range is changed
 - panel state is updated
 - a datasource change has completed.
 - compact mode changes

Note: Changing datasource causes a bunch of actions to be dispatched, we want to update the URL
only when the change set has completed. This is done by checking if the changeDatasource.pending action
has been dispatched and pausing the listener until the changeDatasource.fulfilled action is dispatched.
*/
export function syncToURLPredicate(paused: MutableRefObject<boolean>, action: Action) {
  paused.current = changeDatasource.pending.type === action.type;

  return (
    [
      splitClose.type,
      splitOpen.fulfilled.type,
      runQueries.pending.type,
      changeRangeAction.type,
      changePanelsStateAction.type,
      changeDatasource.fulfilled.type,
      changeCompactModeAction.type,
    ].includes(action.type) && !paused.current
  );
}

export function syncToURL(
  exploreState: ExploreState,
  prevParams: MutableRefObject<UrlQueryMap>,
  initState: MutableRefObject<InitState>,
  location: LocationService
) {
  const panesQueryParams = Object.entries(exploreState.panes).reduce((acc, [id, paneState]) => {
    if (!paneState) {
      return acc;
    }
    return {
      ...acc,
      [id]: getUrlStateFromPaneState(paneState),
    };
  }, {});

  const panes = JSON.stringify(panesQueryParams);

  if (!isEqual(prevParams.current.panes, panes)) {
    // If there's no previous state it means we are mounting explore for the first time,
    // in this case we want to replace the URL instead of pushing a new entry to the history.
    // If the init state is 'pending' it means explore still hasn't finished initializing. in that case we skip
    // pushing a new entry in the history as the first entry will be pushed after initialization.
    const replace =
      (!!prevParams.current.panes && Object.values(prevParams.current.panes).filter(Boolean).length === 0) ||
      initState.current === 'pending' ||
      onlyLogsPanelStateChanged(prevParams.current.panes, panes);

    prevParams.current = {
      panes,
    };

    location.partial({ panes: prevParams.current.panes }, replace);
  }
}

/**
 * The logs panel keeps its display options in the URL, so that a shared link shows the logs in the same way. It sets and
 * clears them by itself when it appears and disappears. With a history entry of its own, such a change would trap the
 * browser's back button: on the entry before it the option is missing, so the panel sets it again and adds the entry again.
 */
function onlyLogsPanelStateChanged(previousPanes: UrlQueryValue, panes: string) {
  if (!previousPanes || typeof previousPanes !== 'string') {
    return false;
  }

  const withoutLogsPanelState = (urlPanes: string) =>
    mapValues(JSON.parse(urlPanes), (pane: ExploreUrlState) => ({
      ...pane,
      panelsState: omit(pane.panelsState, 'logs'),
    }));

  return isEqual(withoutLogsPanelState(previousPanes), withoutLogsPanelState(panes));
}
