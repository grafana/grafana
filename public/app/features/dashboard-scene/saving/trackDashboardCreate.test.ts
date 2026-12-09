import { reportInteraction } from '@grafana/runtime';
import { LabelKeyLifecycle, LifecycleDraft } from 'app/features/apiserver/types';

import { registerDraftDashboardExtension } from './enterprise-components/DraftDashboardExtension';
import { trackDashboardCreate } from './trackDashboardCreate';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportInteraction: jest.fn(),
}));

const registerDraftMode = (enabled: boolean) =>
  registerDraftDashboardExtension({
    isEnabled: () => enabled,
    getCreateLabels: async () => ({}),
    DraftBadge: () => null,
    SaveAndPublishButton: () => null,
  });

describe('trackDashboardCreate', () => {
  beforeEach(() => {
    jest.mocked(reportInteraction).mockClear();
  });

  afterEach(() => {
    registerDraftDashboardExtension(null);
  });

  it('reports dashboards_draft_created for a dashboard stored with the draft label', () => {
    registerDraftMode(true);

    trackDashboardCreate({
      dashboardUid: 'new-uid',
      labels: { [LabelKeyLifecycle]: LifecycleDraft },
      createdFrom: 'template',
    });

    expect(reportInteraction).toHaveBeenCalledTimes(1);
    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_draft_created',
      expect.objectContaining({ dashboardUid: 'new-uid', createdFrom: 'template' })
    );
  });

  it('reports a draft label even when the cached draft mode setting is off', () => {
    registerDraftMode(false);

    trackDashboardCreate({ dashboardUid: 'new-uid', labels: { [LabelKeyLifecycle]: LifecycleDraft } });

    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_draft_created',
      expect.objectContaining({ dashboardUid: 'new-uid', createdFrom: 'unknown' })
    );
  });

  it('reports dashboards_created_without_draft_label when draft mode is on and the label is missing', () => {
    registerDraftMode(true);

    trackDashboardCreate({ dashboardUid: 'new-uid', labels: {}, createdFrom: 'new_dashboard' });

    expect(reportInteraction).toHaveBeenCalledTimes(1);
    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_created_without_draft_label',
      expect.objectContaining({ dashboardUid: 'new-uid', createdFrom: 'new_dashboard', reason: 'label_missing' })
    );
  });

  it('reports the reason as published when the create was saved published', () => {
    registerDraftMode(true);

    trackDashboardCreate({ dashboardUid: 'new-uid', labels: undefined, published: true });

    expect(reportInteraction).toHaveBeenCalledWith(
      'dashboards_created_without_draft_label',
      expect.objectContaining({ reason: 'published' })
    );
  });

  it.each([
    ['draft mode is off', () => registerDraftMode(false)],
    ['no draft extension is registered', () => registerDraftDashboardExtension(null)],
  ])('reports nothing for a create without the draft label when %s', (_name, register) => {
    register();

    trackDashboardCreate({ dashboardUid: 'new-uid', labels: {} });

    expect(reportInteraction).not.toHaveBeenCalled();
  });
});
