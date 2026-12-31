import { AnnoKeyCreatedBy } from 'app/features/apiserver/types';

import { type SavedDashboardView } from './api';

interface ManageContext {
  isSignedIn: boolean;
  userUID: string;
  canWriteDashboard: boolean;
}

// Mirrors the API: a view can be changed or deleted by its creator or by anyone who can write to the dashboard.
export function canManageSavedView(
  view: SavedDashboardView,
  { isSignedIn, userUID, canWriteDashboard }: ManageContext
) {
  if (!isSignedIn) {
    return false;
  }
  const createdBy = view.metadata.annotations?.[AnnoKeyCreatedBy];
  return canWriteDashboard || (Boolean(userUID) && createdBy === `user:${userUID}`);
}
