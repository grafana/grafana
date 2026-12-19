import { type DashboardPreferencesSpec } from '@grafana/api-clients/rtkq/dashboard/v2beta1';

/** UID of the signed-in user for the mock `merged` endpoint: it reads the `user-<this UID>` tier. */
export const MOCK_DASHBOARD_PREFERENCES_USER_UID = 'mock-user-uid';

// Stable reference so importers see in-place changes: the handlers read and write this object, so
// writes persist within a test (reset between tests). Keyed by tier name: `namespace`,
// `folder-<folderUID>` or `user-<userUID>`.
export const mockDashboardPreferences: Record<string, DashboardPreferencesSpec> = {};

export const setupMockDashboardPreferences = () => {
  for (const name of Object.keys(mockDashboardPreferences)) {
    delete mockDashboardPreferences[name];
  }
};

/**
 * Seed one tier of the mock dashboard preferences for a test, replacing that tier's spec.
 * Use this instead of mutating `mockDashboardPreferences` directly.
 */
export const setMockDashboardPreferences = (name: string, spec: DashboardPreferencesSpec) => {
  mockDashboardPreferences[name] = spec;
};
