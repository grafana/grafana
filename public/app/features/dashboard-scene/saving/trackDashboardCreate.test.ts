import { reportInteraction } from '@grafana/runtime';
import { LabelKeyLifecycle, LifecycleDraft } from 'app/features/apiserver/types';

import { registerDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';
import { trackDashboardCreate } from './trackDashboardCreate';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

const draftLabels = { [LabelKeyLifecycle]: LifecycleDraft };

const registerDraftMode = (enabled: boolean) =>
  registerDraftDashboardExtension({
    isEnabled: () => enabled,
    getCreateLabels: async () => ({}),
    DraftBadge: () => null,
    SaveAndPublishButton: () => null,
  });

describe('trackDashboardCreate', () => {
  beforeEach(() => {
    jest.mocked(reportInteraction).mockReset();
  });

  afterEach(() => {
    registerDraftDashboardExtension(null);
  });

  it('reports dashboards_draft_created for a dashboard stored with the draft label', () => {
    registerDraftMode(true);

    trackDashboardCreate({
      dashboardUid: 'new-uid',
      storedLabels: draftLabels,
      requestedLabels: draftLabels,
      createdFrom: 'template',
    });

    expect(reportInteraction).toHaveBeenCalledTimes(1);
    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_draft_created',
      expect.objectContaining({ dashboardUid: 'new-uid', createdFrom: 'template' })
    );
  });

  it('reports a stored draft label even when the cached draft mode setting is off', () => {
    registerDraftMode(false);

    trackDashboardCreate({ dashboardUid: 'new-uid', storedLabels: draftLabels, requestedLabels: draftLabels });

    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_draft_created',
      expect.objectContaining({ dashboardUid: 'new-uid', createdFrom: 'unknown' })
    );
  });

  it('reports label_missing when the draft label was requested but not stored', () => {
    registerDraftMode(false);

    trackDashboardCreate({
      dashboardUid: 'new-uid',
      storedLabels: {},
      requestedLabels: draftLabels,
      createdFrom: 'new_dashboard',
    });

    expect(reportInteraction).toHaveBeenCalledTimes(1);
    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_created_without_draft_label',
      expect.objectContaining({ dashboardUid: 'new-uid', createdFrom: 'new_dashboard', reason: 'label_missing' })
    );
  });

  it('does not report label_missing when the cached setting is on but no label was requested', () => {
    // getCreateLabels() read draft mode fresh and found it off
    registerDraftMode(true);

    trackDashboardCreate({ dashboardUid: 'new-uid', storedLabels: {}, requestedLabels: {} });

    expect(reportInteraction).not.toHaveBeenCalled();
  });

  it('reports the reason as published when the create was saved published while draft mode is on', () => {
    registerDraftMode(true);

    trackDashboardCreate({
      dashboardUid: 'new-uid',
      storedLabels: undefined,
      requestedLabels: undefined,
      published: true,
    });

    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_created_without_draft_label',
      expect.objectContaining({ reason: 'published' })
    );
  });

  it.each([
    ['draft mode is off', () => registerDraftMode(false)],
    ['no draft extension is registered', () => registerDraftDashboardExtension(null)],
  ])('reports nothing for a create saved published when %s', (_name, register) => {
    register();

    trackDashboardCreate({ dashboardUid: 'new-uid', storedLabels: {}, requestedLabels: undefined, published: true });

    expect(reportInteraction).not.toHaveBeenCalled();
  });

  it('does not throw when reporting throws', () => {
    registerDraftMode(true);
    jest.mocked(reportInteraction).mockImplementation(() => {
      throw new Error('tracking failed');
    });

    expect(() =>
      trackDashboardCreate({ dashboardUid: 'new-uid', storedLabels: draftLabels, requestedLabels: draftLabels })
    ).not.toThrow();
  });
});
