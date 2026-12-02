import { http, HttpResponse } from 'msw';
import { createRef } from 'react';
import { render, screen, waitFor } from 'test/test-utils';

import { openAssistant } from '@grafana/assistant';
import { type DataSourceInstanceListItem } from '@grafana/data';
import { locationService, setBackendSrv } from '@grafana/runtime';
import {
  useFlagAssistantFrontendToolsDashboardTemplates,
  useFlagDashboardTemplatesAssistantButton,
} from '@grafana/runtime/internal';
import server, { setupMockServer } from '@grafana/test-utils/server';
import { backendSrv } from 'app/core/services/backend_srv';

import { GrafanaTemplatesTab } from './GrafanaTemplatesTab';
import { TemplateDashboardInteractions } from './interactions';
import { getTemplateStartFrom } from './utils/templateStartFrom';

jest.mock('@grafana/runtime', () => {
  const actual = jest.requireActual('@grafana/runtime');
  return {
    ...actual,
    locationService: {
      ...actual.locationService,
      push: jest.fn(),
      getHistory: () => actual.locationService,
    },
  };
});

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  openAssistant: jest.fn(),
  useAssistant: jest.fn(() => ({ isAvailable: true, openAssistant: jest.fn() })),
  createAssistantContextItem: jest.fn((type: string, data: object) => ({ type, ...data })),
}));

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  useFlagDashboardTemplatesAssistantButton: jest.fn(() => false),
  useFlagAssistantFrontendToolsDashboardTemplates: jest.fn(() => false),
}));

jest.mock('./utils/templateStartFrom', () => ({ getTemplateStartFrom: jest.fn() }));

setBackendSrv(backendSrv);
setupMockServer();

const testDataSource = {
  name: 'Test Data Source',
  uid: 'test-data-source-uid',
  type: 'grafana-testdata-datasource',
} as DataSourceInstanceListItem;

function renderTab(props: Partial<Parameters<typeof GrafanaTemplatesTab>[0]> = {}) {
  const loadedFiredRef = createRef<boolean>() as { current: boolean };
  loadedFiredRef.current = true;
  return render(
    <GrafanaTemplatesTab
      entryPoint=""
      testDataSource={testDataSource}
      onClose={jest.fn()}
      loadedFiredRef={loadedFiredRef}
      {...props}
    />
  );
}

describe('GrafanaTemplatesTab', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    server.use(
      http.get('/api/gnet/dashboards', () =>
        HttpResponse.json({
          page: 1,
          pages: 1,
          items: [
            {
              id: 1,
              name: 'RED metrics',
              description: 'Rate, errors and duration',
              slug: 'red-metrics',
              downloads: 10,
              datasource: 'testdata',
            },
          ],
        })
      )
    );
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  describe('Customize with Assistant', () => {
    beforeEach(() => {
      jest.mocked(useFlagDashboardTemplatesAssistantButton).mockReturnValue(true);
      jest.mocked(useFlagAssistantFrontendToolsDashboardTemplates).mockReturnValue(true);
    });

    it('has the Assistant start from the template without opening its page, where it can', async () => {
      const startFrom = {
        spec: { title: 'RED metrics', elements: {}, layout: { kind: 'GridLayout', spec: { items: [] } } },
        query: { assistantSource: 'assistant_button' },
      };
      jest.mocked(getTemplateStartFrom).mockResolvedValue(startFrom);
      const onClose = jest.fn();
      const { user } = renderTab({ onClose });

      await user.click(await screen.findByRole('button', { name: 'Customize with Assistant: RED metrics' }));

      await waitFor(() =>
        expect(openAssistant).toHaveBeenCalledWith(
          expect.objectContaining({ origin: 'dashboard-library/use-dashboard', mode: 'dashboarding', startFrom })
        )
      );
      expect(getTemplateStartFrom).toHaveBeenCalledWith(
        expect.stringMatching(/^\/dashboard\/template\?.*gnetId=1&.*assistantSource=assistant_button$/)
      );
      expect(onClose).toHaveBeenCalled();
      expect(locationService.push).not.toHaveBeenCalled();
    });

    it('opens the template page, then the Assistant, where the Assistant cannot start from it', async () => {
      jest.mocked(getTemplateStartFrom).mockResolvedValue(undefined);
      const { user } = renderTab();

      await user.click(await screen.findByRole('button', { name: 'Customize with Assistant: RED metrics' }));

      await waitFor(() =>
        expect(locationService.push).toHaveBeenCalledWith(
          expect.stringMatching(/^\/dashboard\/template\?.*gnetId=1&.*assistantSource=assistant_button$/)
        )
      );
      expect(openAssistant).toHaveBeenCalledWith(expect.objectContaining({ startFrom: undefined }));
      // So the prompt goes out on the template page, which the Assistant then adopts.
      expect(jest.mocked(locationService.push).mock.invocationCallOrder[0]).toBeLessThan(
        jest.mocked(openAssistant).mock.invocationCallOrder[0]
      );
    });

    it('reports the click as the template modal reports Customize with Assistant', async () => {
      jest.mocked(getTemplateStartFrom).mockResolvedValue(undefined);
      const itemClicked = jest.spyOn(TemplateDashboardInteractions, 'itemClicked').mockResolvedValue();
      const { user } = renderTab();

      await user.click(await screen.findByRole('button', { name: 'Customize with Assistant: RED metrics' }));

      expect(itemClicked).toHaveBeenCalledWith(expect.objectContaining({ libraryItemId: '1', action: 'assistant' }));
    });
  });

  describe('select mode', () => {
    it('hands the picked template to the caller as Assistant context instead of opening it', async () => {
      const onSelectTemplate = jest.fn();
      const { user } = renderTab({ onSelectTemplate });

      await user.click(await screen.findByRole('button', { name: 'Attach template: RED metrics' }));

      expect(onSelectTemplate).toHaveBeenCalledWith({
        id: 'grafana:1',
        kind: 'template_dashboard',
        url: expect.stringMatching(/^\/dashboard\/template\?.*gnetId=1&.*assistantSource=assistant_button$/),
        contextItem: expect.objectContaining({ title: 'RED metrics' }),
      });
      expect(locationService.push).not.toHaveBeenCalled();
    });

    it('opens the picked template with the entry point of the surface it was picked on', async () => {
      const onSelectTemplate = jest.fn();
      const { user } = renderTab({ onSelectTemplate, entryPoint: 'emptyDashboardPrompt' });

      await user.click(await screen.findByRole('button', { name: 'Attach template: RED metrics' }));

      expect(onSelectTemplate).toHaveBeenCalledWith(
        expect.objectContaining({ url: expect.stringContaining('sourceEntryPoint=empty_dashboard_prompt') })
      );
    });

    it('reports a failed fetch with no count, so the failure does not read as none', async () => {
      jest.spyOn(console, 'error').mockImplementation(() => {});
      server.use(
        http.get('/api/gnet/dashboards', () => HttpResponse.json({ message: 'unavailable' }, { status: 503 }))
      );
      const onTemplatesLoad = jest.fn();
      renderTab({ onSelectTemplate: jest.fn(), onTemplatesLoad });

      await waitFor(() => expect(onTemplatesLoad).toHaveBeenCalled());
      expect(onTemplatesLoad).toHaveBeenCalledTimes(1);
      expect(onTemplatesLoad).toHaveBeenCalledWith(undefined);
    });

    it('renders nothing when there are no templates, to leave the shared grid alone', async () => {
      server.use(http.get('/api/gnet/dashboards', () => HttpResponse.json({ page: 1, pages: 1, items: [] })));
      const onTemplatesLoad = jest.fn();
      const { container } = renderTab({ onSelectTemplate: jest.fn(), onTemplatesLoad });

      // Skeletons show while loading, then nothing: no empty state taking a card's slot.
      await waitFor(() => expect(container).toBeEmptyDOMElement());
      expect(onTemplatesLoad).toHaveBeenLastCalledWith(0);
    });

    it('reports how many templates there are before the search, once they load', async () => {
      const onTemplatesLoad = jest.fn();
      renderTab({ onSelectTemplate: jest.fn(), onTemplatesLoad, searchQuery: 'no such template' });

      await waitFor(() => expect(onTemplatesLoad).toHaveBeenCalled());
      // Not while loading: an early 0 would read as an account with no templates.
      expect(onTemplatesLoad).toHaveBeenCalledTimes(1);
      expect(onTemplatesLoad).toHaveBeenCalledWith(1);
      expect(screen.queryByRole('button', { name: /^Attach template: / })).not.toBeInTheDocument();
    });

    it('previews the template on its dashboard page in a new tab', async () => {
      const open = jest.spyOn(window, 'open').mockImplementation(() => null);
      const { user } = renderTab({ onSelectTemplate: jest.fn() });

      await user.click(await screen.findByRole('button', { name: 'Preview template: RED metrics' }));

      expect(open).toHaveBeenCalledWith(
        expect.stringMatching(/\/dashboard\/template\?.*gnetId=1/),
        '_blank',
        'noopener,noreferrer'
      );
      expect(locationService.push).not.toHaveBeenCalled();
    });

    it('shows the templates that match the search, sorted as asked', async () => {
      server.use(
        http.get('/api/gnet/dashboards', () =>
          HttpResponse.json({
            page: 1,
            pages: 1,
            items: [
              { id: 1, name: 'RED metrics', description: 'Rate, errors and duration', slug: 'red', downloads: 1 },
              { id: 2, name: 'USE method', description: 'Utilization and saturation', slug: 'use', downloads: 1 },
              { id: 3, name: 'Golden signals', description: 'Latency, traffic, errors', slug: 'gold', downloads: 1 },
            ],
          })
        )
      );
      renderTab({ onSelectTemplate: jest.fn(), searchQuery: 'ERRORS', sortOrder: 'desc' });

      await screen.findByRole('button', { name: 'Attach template: RED metrics' });
      const titles = screen
        .getAllByRole('button', { name: /^Attach template: / })
        .map((b) => b.getAttribute('aria-label'));
      expect(titles).toEqual(['Attach template: RED metrics', 'Attach template: Golden signals']);
    });

    it('reports attaching a template as the template modal reports its clicks, placed on the prompt', async () => {
      const itemClicked = jest.spyOn(TemplateDashboardInteractions, 'itemClicked').mockResolvedValue();
      const { user } = renderTab({ onSelectTemplate: jest.fn(), entryPoint: 'emptyDashboardPrompt' });

      await user.click(await screen.findByRole('button', { name: 'Attach template: RED metrics' }));

      expect(itemClicked).toHaveBeenCalledWith({
        contentKind: 'template_dashboard',
        datasourceTypes: ['grafana-testdata-datasource'],
        libraryItemId: '1',
        libraryItemTitle: 'RED metrics',
        sourceEntryPoint: 'empty_dashboard_prompt',
        eventLocation: 'empty_dashboard_prompt',
        discoveryMethod: 'browse',
        action: 'attach_template',
      });
    });

    it('does not report taking the attached template off the prompt', async () => {
      const itemClicked = jest.spyOn(TemplateDashboardInteractions, 'itemClicked').mockResolvedValue();
      const onSelectTemplate = jest.fn();
      const { user } = renderTab({ onSelectTemplate, selectedTemplateId: 'grafana:1' });

      await user.click(await screen.findByRole('button', { name: 'Attach template: RED metrics' }));

      expect(onSelectTemplate).toHaveBeenCalled();
      expect(itemClicked).not.toHaveBeenCalled();
    });

    it('reports a preview as viewing the template, found by search when one is on', async () => {
      jest.spyOn(window, 'open').mockImplementation(() => null);
      const itemClicked = jest.spyOn(TemplateDashboardInteractions, 'itemClicked').mockResolvedValue();
      const { user } = renderTab({ onSelectTemplate: jest.fn(), searchQuery: 'red' });

      await user.click(await screen.findByRole('button', { name: 'Preview template: RED metrics' }));

      expect(itemClicked).toHaveBeenCalledWith(
        expect.objectContaining({ action: 'view_template', discoveryMethod: 'search' })
      );
    });

    it('marks the selected template', async () => {
      renderTab({ onSelectTemplate: jest.fn(), selectedTemplateId: 'grafana:1' });

      expect(await screen.findByRole('button', { name: 'Attach template: RED metrics' })).toHaveAttribute(
        'aria-pressed',
        'true'
      );
    });
  });

  it('opens the template without select mode', async () => {
    const itemClicked = jest.spyOn(TemplateDashboardInteractions, 'itemClicked').mockResolvedValue();
    const { user } = renderTab();

    await user.click(await screen.findByRole('button', { name: 'View template: RED metrics' }));

    expect(itemClicked).toHaveBeenCalledWith(
      expect.objectContaining({ action: 'view_template', eventLocation: 'browse_dashboards_page' })
    );
    expect(locationService.push).toHaveBeenCalledWith(expect.stringMatching(/^\/dashboard\/template\?.*gnetId=1/));
    expect(screen.queryByRole('button', { name: 'Attach template: RED metrics' })).not.toBeInTheDocument();
  });
});
