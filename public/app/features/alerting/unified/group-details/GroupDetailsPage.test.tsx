import { uniqueId } from 'lodash';
import { HttpResponse, http } from 'msw';
import { Route, Routes } from 'react-router-dom-v5-compat';
import { type Props } from 'react-virtualized-auto-sizer';
import { render, screen, waitFor, within } from 'test/test-utils';
import { byRole } from 'testing-library-selector';

import { setPluginLinksHook } from '@grafana/runtime';
import { AccessControlAction } from 'app/types/accessControl';
import {
  type GrafanaPromRuleGroupDTO,
  type GrafanaPromRulesResponse,
  PromRuleType,
} from 'app/types/unified-alerting-dto';

import { RULER_CONFIG_API_PROBE_GROUP, RULER_CONFIG_API_PROBE_NAMESPACE } from '../api/ruler';
import { setupMswServer } from '../mockApi';
import { grantUserPermissions, mockGrafanaPromAlertingRule, mockRulerGrafanaRule, mockRulerRuleGroup } from '../mocks';
import {
  mimirDataSource,
  setFolderResponse,
  setGrafanaRuleGroupExportResolver,
  setPrometheusRules,
  setRulerRuleGroupHandler,
  setRulerRuleGroupResolver,
} from '../mocks/server/configure';
import { alertingFactory } from '../mocks/server/db';
import { RuleActionsButtons } from '../rule-list/components/RuleActionsButtons.V2';
import { KnownProvenance } from '../types/knownProvenance';

import GroupDetailsPage from './GroupDetailsPage';

jest.mock('@grafana/assistant', () => ({
  useAssistant: () => ({ isAvailable: false, openAssistant: jest.fn() }),
}));

jest.mock('../rule-list/components/RuleActionsButtons.V2', () => {
  const actual = jest.requireActual('../rule-list/components/RuleActionsButtons.V2');
  return { ...actual, RuleActionsButtons: jest.fn(actual.RuleActionsButtons) };
});
const mockRuleActionsButtons = jest.mocked(RuleActionsButtons);

jest.mock('react-virtualized-auto-sizer', () => {
  return ({ children }: Props) =>
    children({
      height: 600,
      scaledHeight: 600,
      scaledWidth: 1,
      width: 1,
    });
});

const ui = {
  header: byRole('heading', { level: 1 }),
  editLink: byRole('link', { name: 'Edit' }),
  exportButton: byRole('button', { name: 'Export' }),
  ruleItem: byRole('treeitem'),
  export: {
    dialog: byRole('dialog', { name: /Export .* rules/ }),
    jsonTab: byRole('tab', { name: /JSON/ }),
    yamlTab: byRole('tab', { name: /YAML/ }),
    hclTab: byRole('tab', { name: /Terraform \(HCL\)/ }),
    editor: byRole('textbox', { name: 'Export preview' }),
    copyCodeButton: byRole('button', { name: 'Copy code' }),
    downloadButton: byRole('button', { name: 'Download' }),
  },
};

const server = setupMswServer();

describe('GroupDetailsPage', () => {
  beforeEach(() => {
    // mock this...
    setPluginLinksHook(() => ({
      links: [],
      isLoading: false,
    }));

    grantUserPermissions([
      AccessControlAction.AlertingRuleRead,
      AccessControlAction.AlertingRuleUpdate,
      AccessControlAction.AlertingRuleExternalRead,
      AccessControlAction.AlertingRuleExternalWrite,
      AccessControlAction.FoldersRead,
    ]);
  });

  describe('Grafana managed rules', () => {
    const folder = { uid: 'test-folder-uid', canSave: true, title: 'test-folder-title' } as const;

    const rule1 = mockRulerGrafanaRule({ for: '10m' }, { title: 'High CPU Usage', uid: uniqueId() });
    const rule2 = mockRulerGrafanaRule({ for: '5m' }, { title: 'Memory Pressure', uid: uniqueId() });

    const provisionedRule = mockRulerGrafanaRule(
      { for: '10m' },
      { uid: uniqueId(), title: 'Provisioned Rule', provenance: 'api' }
    );

    const group = mockRulerRuleGroup({
      name: 'test-group-cpu',
      interval: '3m',
      rules: [rule1, rule2],
    });
    const promGroup: GrafanaPromRuleGroupDTO = {
      name: group.name,
      rules: [
        mockGrafanaPromAlertingRule({
          uid: rule1.grafana_alert.uid,
          name: rule1.grafana_alert.title,
        }),
        mockGrafanaPromAlertingRule({
          uid: rule2.grafana_alert.uid,
          name: rule2.grafana_alert.title,
        }),
      ],
      interval: 180,
      folderUid: folder.uid,
      file: folder.title,
    };

    const provisionedGroup = mockRulerRuleGroup({
      name: 'provisioned-group-cpu',
      interval: '15m',
      rules: [provisionedRule],
    });
    const promProvisionedGroup: GrafanaPromRuleGroupDTO = {
      name: provisionedGroup.name,
      interval: 900,
      rules: [
        mockGrafanaPromAlertingRule({
          uid: provisionedRule.grafana_alert.uid,
          name: provisionedRule.grafana_alert.title,
          provenance: provisionedRule.grafana_alert.provenance,
        }),
      ],
      folderUid: folder.uid,
      file: folder.title,
    };

    beforeEach(() => {
      setRulerRuleGroupHandler({ response: HttpResponse.json(group) });
      server.use(
        http.get('/api/prometheus/grafana/api/v1/rules', () =>
          HttpResponse.json<GrafanaPromRulesResponse>({
            status: 'success',
            data: {
              groups: [promGroup],
            },
          })
        )
      );

      setFolderResponse(folder);
      setGrafanaRuleGroupExportResolver(({ request }) => {
        const url = new URL(request.url);
        if (url.searchParams.get('format') === 'hcl') {
          return HttpResponse.text('resource "grafana_rule_group" "alerts" {\n  name = "test-group-cpu"\n}');
        }
        return HttpResponse.text(
          url.searchParams.get('format') === 'yaml' ? 'Yaml Export Content' : 'Json Export Content'
        );
      });
    });

    it('should render grafana rules group based on the Ruler API', async () => {
      // Act
      renderGroupDetailsPage('grafana', 'test-folder-uid', group.name);

      const header = await ui.header.find();
      const editLink = await ui.editLink.find();

      // Assert
      expect(header).toHaveTextContent('test-group-cpu');
      expect(await screen.findByRole('link', { name: /test-folder-title/ })).toBeInTheDocument();
      expect(await screen.findByText(group.interval!)).toBeInTheDocument();
      expect(editLink).toHaveAttribute(
        'href',
        '/alerting/grafana/namespaces/test-folder-uid/groups/test-group-cpu/edit?returnTo=%2Falerting%2Fgrafana%2Fnamespaces%2Ftest-folder-uid%2Fgroups%2Ftest-group-cpu%2Fview'
      );

      expect(await screen.findByRole('treeitem', { name: rule1.grafana_alert.title })).toBeInTheDocument();

      const alertRuleItems = await ui.ruleItem.findAll();
      expect(alertRuleItems).toHaveLength(2);

      // assert rule 1
      expect(within(alertRuleItems[0]).getByRole('link', { name: rule1.grafana_alert.title })).toHaveAttribute(
        'href',
        `/alerting/grafana/${rule1.grafana_alert.uid}/view`
      );
      expect(alertRuleItems[0]).toHaveTextContent(rule1.grafana_alert.title);

      // assert rule 2
      expect(within(alertRuleItems[1]).getByRole('link', { name: rule2.grafana_alert.title })).toHaveAttribute(
        'href',
        `/alerting/grafana/${rule2.grafana_alert.uid}/view`
      );
      expect(alertRuleItems[1]).toHaveTextContent(rule2.grafana_alert.title);
    });

    describe('rule row re-renders', () => {
      const actualRuleActionsButtons = jest.requireActual(
        '../rule-list/components/RuleActionsButtons.V2'
      ).RuleActionsButtons;

      beforeEach(() => {
        mockRuleActionsButtons.mockClear();
        // The real actions re-render themselves as their ability queries resolve, which would hide whether a row did
        mockRuleActionsButtons.mockImplementation(() => null);
      });

      afterEach(() => {
        mockRuleActionsButtons.mockImplementation(actualRuleActionsButtons);
      });

      it('does not re-render the rows when the page re-renders', async () => {
        const { rerender } = renderGroupDetailsPage('grafana', folder.uid, group.name);

        expect(await screen.findByRole('treeitem', { name: rule1.grafana_alert.title })).toBeInTheDocument();
        expect(ui.ruleItem.getAll()).toHaveLength(2);
        // The folder title replaces its uid as namespaceName, which legitimately re-renders the rows
        expect(await screen.findByRole('link', { name: /test-folder-title/ })).toBeInTheDocument();
        const rendersAfterLoad = mockRuleActionsButtons.mock.calls.length;
        expect(rendersAfterLoad).toBeGreaterThan(0);

        rerender(groupDetailsPageRoutes());

        expect(mockRuleActionsButtons).toHaveBeenCalledTimes(rendersAfterLoad);
      });
    });

    it('should render error alert when API returns an error', async () => {
      // Mock an error response from the API
      setRulerRuleGroupResolver((req) => {
        return HttpResponse.json({ error: 'Failed to fetch rule group' }, { status: 500 });
      });

      // Act
      renderGroupDetailsPage('grafana', 'test-folder-uid', group.name);

      // Assert
      expect(await screen.findByText('Error loading the group')).toBeInTheDocument();
      expect(await screen.findByText(/Failed to fetch rule group/)).toBeInTheDocument();
    });

    it('should render "not found" when group does not exist', async () => {
      // Mock a 404 response
      setRulerRuleGroupResolver((req) => {
        return HttpResponse.json({ error: 'rule group does not exist' }, { status: 404 });
      });

      // Act
      renderGroupDetailsPage('grafana', 'test-folder-uid', 'non-existing-group');

      const notFoundAlert = await screen.findByRole('alert', { name: /Error loading the group/ });

      // Assert
      expect(notFoundAlert).toBeInTheDocument();
      expect(notFoundAlert).toHaveTextContent(/rule group does not exist/);
      expect(screen.getByTestId('data-testid entity-not-found')).toHaveTextContent(
        'test-folder-uid/non-existing-group'
      );
    });

    it('should not show edit button when user lacks edit permissions', async () => {
      // Remove edit permissions
      grantUserPermissions([AccessControlAction.AlertingRuleRead, AccessControlAction.AlertingRuleExternalRead]);

      // Act
      renderGroupDetailsPage('grafana', 'test-folder-uid', group.name);

      // Wait until rule items are rendered
      expect(await screen.findByRole('treeitem', { name: rule1.grafana_alert.title })).toBeInTheDocument();
      const alertRuleItems = ui.ruleItem.getAll();

      // Assert
      expect(alertRuleItems).toHaveLength(2);
      expect(ui.editLink.query()).not.toBeInTheDocument(); // Edit button should not be present
    });

    it('should not show edit button when folder cannot be saved', async () => {
      setFolderResponse({ uid: 'test-folder-uid', canSave: false });

      // Act
      renderGroupDetailsPage('grafana', 'test-folder-uid', group.name);

      // wait for rule items to render
      expect(await screen.findByRole('treeitem', { name: rule1.grafana_alert.title })).toBeInTheDocument();

      const alertRuleItems = await ui.ruleItem.findAll();

      // Assert
      expect(alertRuleItems).toHaveLength(2);
      expect(ui.editLink.query()).not.toBeInTheDocument(); // Edit button should not be present
    });

    it('should not allow editing if the group is provisioned', async () => {
      setRulerRuleGroupHandler({ response: HttpResponse.json(provisionedGroup) });
      server.use(
        http.get('/api/prometheus/grafana/api/v1/rules', () =>
          HttpResponse.json<GrafanaPromRulesResponse>({
            status: 'success',
            data: {
              groups: [promProvisionedGroup],
            },
          })
        )
      );

      // Act
      renderGroupDetailsPage('grafana', 'test-folder-uid', provisionedGroup.name);
      // wait for rule items to render
      expect(await screen.findByRole('treeitem', { name: provisionedRule.grafana_alert.title })).toBeInTheDocument();

      const alertRuleItems = await ui.ruleItem.findAll();

      // Assert
      expect(alertRuleItems).toHaveLength(1);
      expect(alertRuleItems[0]).toHaveTextContent('Provisioned Rule');
      expect(ui.editLink.query()).not.toBeInTheDocument();
      expect(ui.exportButton.query()).toBeInTheDocument();
    });

    describe.each([PromRuleType.Alerting, PromRuleType.Recording])('%s rule badges', (type) => {
      it.each([
        { provenance: KnownProvenance.ConvertedPrometheus, badge: 'Imported' },
        { provenance: KnownProvenance.API, badge: 'Provisioned' },
        { provenance: KnownProvenance.File, badge: 'Provisioned' },
        { provenance: undefined, badge: undefined },
      ])('shows the expected badge for provenance "$provenance"', async ({ provenance, badge }) => {
        const rule = { ...mockGrafanaPromAlertingRule({ provenance }), type };
        server.use(
          http.get('/api/prometheus/grafana/api/v1/rules', () =>
            HttpResponse.json<GrafanaPromRulesResponse>({
              status: 'success',
              data: { groups: [{ ...promGroup, rules: [rule] }] },
            })
          )
        );

        renderGroupDetailsPage('grafana', folder.uid, group.name);

        expect(await screen.findByRole('link', { name: rule.name })).toHaveAttribute(
          'href',
          `/alerting/grafana/${rule.uid}/view`
        );
        const ruleItem = screen.getByRole('treeitem');
        if (badge) {
          expect(within(ruleItem).getByText(badge)).toBeInTheDocument();
        }
        for (const otherBadge of ['Imported', 'Provisioned'].filter((text) => text !== badge)) {
          expect(within(ruleItem).queryByText(otherBadge)).not.toBeInTheDocument();
        }
      });
    });

    it('should allow exporting groups', async () => {
      // Act
      const { user } = renderGroupDetailsPage('grafana', 'test-folder-uid', group.name);

      // Assert
      const exportButton = await ui.exportButton.find();
      expect(exportButton).toBeInTheDocument();

      await user.click(exportButton);

      const drawer = await ui.export.dialog.find();

      expect(ui.export.yamlTab.get(drawer)).toHaveAttribute('aria-selected', 'true');
      await waitFor(() => {
        expect(ui.export.editor.get(drawer)).toHaveTextContent('Yaml Export Content');
      });

      await user.click(ui.export.jsonTab.get(drawer));
      await waitFor(() => {
        expect(ui.export.editor.get(drawer)).toHaveTextContent('Json Export Content');
      });

      await user.click(ui.export.hclTab.get(drawer));
      await waitFor(() => {
        expect(ui.export.editor.get(drawer)).toHaveTextContent('resource "grafana_rule_group" "alerts"');
      });

      expect(ui.export.copyCodeButton.get(drawer)).toBeInTheDocument();
      expect(ui.export.downloadButton.get(drawer)).toBeInTheDocument();
    });
  });

  describe('Prometheus rules', () => {
    it('should render vanilla prometheus rules group', async () => {
      const promDs = alertingFactory.dataSource.build({ uid: 'prometheus', name: 'Prometheus' });
      const group = alertingFactory.prometheus.group.build({ name: 'test-group-cpu', interval: 500 });
      setPrometheusRules({ uid: promDs.uid }, [group]);

      // Act
      renderGroupDetailsPage(promDs.uid, 'test-prom-namespace', 'test-group-cpu');

      // Assert
      const header = await ui.header.find();

      expect(header).toHaveTextContent('test-group-cpu');
      expect(await screen.findByText(/test-group-cpu/)).toBeInTheDocument();
      expect(await screen.findByText(/8m20s/)).toBeInTheDocument();
      expect(ui.editLink.query()).not.toBeInTheDocument();
      expect(ui.exportButton.query()).not.toBeInTheDocument();
    });
  });

  describe('Mimir rules', () => {
    it('should render mimir rules group', async () => {
      const { dataSource: mimirDs } = mimirDataSource();

      const group = alertingFactory.ruler.group.build({ name: 'test-group-cpu', interval: '11m40s' });
      setRulerRuleGroupResolver((req) => {
        if (
          req.params.namespace === RULER_CONFIG_API_PROBE_NAMESPACE &&
          req.params.groupName === RULER_CONFIG_API_PROBE_GROUP
        ) {
          return HttpResponse.json({ message: 'group does not exist' }, { status: 404 });
        }
        if (req.params.namespace === 'test-mimir-namespace' && req.params.groupName === 'test-group-cpu') {
          return HttpResponse.json(group);
        }
        return HttpResponse.json({ error: 'Group not found' }, { status: 404 });
      });

      renderGroupDetailsPage(mimirDs.uid, 'test-mimir-namespace', 'test-group-cpu');

      const header = await ui.header.find();
      const editLink = await ui.editLink.find();

      expect(header).toHaveTextContent('test-group-cpu');
      expect(await screen.findByText(/test-mimir-namespace/)).toBeInTheDocument();
      expect(await screen.findByText(/11m40s/)).toBeInTheDocument();
      expect(editLink).toHaveAttribute(
        'href',
        `/alerting/mimir/namespaces/test-mimir-namespace/groups/test-group-cpu/edit?returnTo=%2Falerting%2Fmimir%2Fnamespaces%2Ftest-mimir-namespace%2Fgroups%2Ftest-group-cpu%2Fview`
      );
      expect(ui.exportButton.query()).not.toBeInTheDocument();
    });

    it('should keep showing the error when the group does not exist', async () => {
      const { dataSource: mimirDs } = mimirDataSource();

      setRulerRuleGroupResolver(() => HttpResponse.json({ message: 'group does not exist' }, { status: 404 }));

      renderGroupDetailsPage(mimirDs.uid, 'test-mimir-namespace', 'non-existing-group');

      // The group loader refetches the failed query on mount; the page must stay on the error, not go back to loading
      expect(await screen.findByText(/The group is being deleted/)).toBeInTheDocument();
      expect(screen.getByRole('alert', { name: /Error loading the group/ })).toHaveTextContent(/group does not exist/);
    });
  });

  describe('Ungrouped rules', () => {
    it('shows EntityNotFound for ungrouped artificial group names', async () => {
      const ruleUid = 'dfkgj15gwrawwa';
      const artificialGroupName = `no_group_for_rule_${ruleUid}`.padEnd(200, '*');

      renderGroupDetailsPage('grafana', 'test-folder-uid', artificialGroupName);

      expect(await screen.findByText('Group not found')).toBeInTheDocument();
      expect(ui.editLink.query()).not.toBeInTheDocument();
      expect(ui.exportButton.query()).not.toBeInTheDocument();
    });
  });
});

const groupDetailsPageRoutes = () => (
  <Routes>
    <Route
      path="/alerting/:dataSourceUid/namespaces/:namespaceId/groups/:groupName/view"
      element={<GroupDetailsPage />}
    />
  </Routes>
);

function renderGroupDetailsPage(dsUid: string, namespaceId: string, groupName: string) {
  return render(groupDetailsPageRoutes(), {
    historyOptions: { initialEntries: [`/alerting/${dsUid}/namespaces/${namespaceId}/groups/${groupName}/view`] },
  });
}
