import { type SavedDashboardView } from './api';
import { canManageSavedView } from './permissions';

function viewBy(createdBy?: string): SavedDashboardView {
  return {
    apiVersion: 'dashboardviews.grafana.app/v0alpha1',
    kind: 'SavedDashboardView',
    metadata: {
      name: 'view-1',
      resourceVersion: '1',
      creationTimestamp: '',
      annotations: createdBy ? { 'grafana.app/createdBy': createdBy } : {},
    },
    spec: { dashboardUID: 'dash-1', name: 'View', timeRange: { from: 'now-6h', to: 'now' }, variables: [] },
  };
}

const viewer = { isSignedIn: true, userUID: 'u1', canWriteDashboard: false };

describe('canManageSavedView', () => {
  it('allows the creator', () => {
    expect(canManageSavedView(viewBy('user:u1'), viewer)).toBe(true);
  });

  it("denies another viewer's view", () => {
    expect(canManageSavedView(viewBy('user:u2'), viewer)).toBe(false);
  });

  it('allows anyone who can write to the dashboard', () => {
    expect(canManageSavedView(viewBy('user:u2'), { ...viewer, canWriteDashboard: true })).toBe(true);
  });

  it('denies a view with no recorded creator unless they can write', () => {
    expect(canManageSavedView(viewBy(), viewer)).toBe(false);
    expect(canManageSavedView(viewBy(), { ...viewer, canWriteDashboard: true })).toBe(true);
  });

  it('never matches an empty user UID', () => {
    expect(canManageSavedView(viewBy('user:'), { ...viewer, userUID: '' })).toBe(false);
  });

  it('denies anonymous viewers even for dashboard writers', () => {
    expect(canManageSavedView(viewBy('user:u1'), { ...viewer, isSignedIn: false, canWriteDashboard: true })).toBe(
      false
    );
  });
});
