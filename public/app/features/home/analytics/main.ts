import { defineFeatureEvents } from '@grafana/runtime/unstable';

import {
  type RecommendationsShown,
  type ClearHistoryClicked,
  type CtaClicked,
  type OwnedScopeResolved,
  type RecentActivityFilterChanged,
  type RecentActivityShown,
  type SolutionFilterChanged,
  type TabChanged,
} from './types';

const createHomepageEvent = defineFeatureEvents('grafana', 'homepage');

/** Fired when the user clicks a tab on the homepage. */
export const tabChanged = createHomepageEvent<TabChanged>('tab_changed');

/** Fired when the user is shown recommendations on the homepage. */
export const recommendationsShown = createHomepageEvent<RecommendationsShown>('recommendations_shown');

/** Fired when the user clears their recent activity history. */
export const clearHistoryClicked = createHomepageEvent<ClearHistoryClicked>('clear_history_clicked');

/** Fired once each time the Recent activity tab is displayed with its loaded history, including an empty one. */
export const recentActivityShown = createHomepageEvent<RecentActivityShown>('recent_activity_shown');

/** Fired when the user picks a kind in the Recent activity filter. */
export const recentActivityFilterChanged = createHomepageEvent<RecentActivityFilterChanged>(
  'recent_activity_filter_changed'
);

/**
 * Fired when the user clicks a tracked call-to-action on a homepage widget.
 * Coverage is the surfaces/actions enumerated in CtaClicked, not every homepage link.
 */
export const ctaClicked = createHomepageEvent<CtaClicked>('cta_clicked');

/** Fired when the user saves, clears or restores the default of a solution card's scope in its filter dialog. */
export const solutionFilterChanged = createHomepageEvent<SolutionFilterChanged>('solution_filter_changed');

/** Fired once per homepage mount, when the shell paints. */
export const homepageViewed = createHomepageEvent('viewed');

/**
 * Fired each time the Knowledge Graph lookup of what the user's teams own settles. Homepage sections
 * share one lookup per cache window, so a view inside that window reports none.
 */
export const ownedScopeResolved = createHomepageEvent<OwnedScopeResolved>('owned_scope_resolved');
