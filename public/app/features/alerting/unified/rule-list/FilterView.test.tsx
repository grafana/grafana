import { HttpResponse } from 'msw';
import { act, render, screen, waitFor, waitForElementToBeRemoved, within } from 'test/test-utils';

import { config, setPluginComponentsHook, setPluginLinksHook, setReturnToPreviousHook } from '@grafana/runtime';
import { AccessControlAction } from 'app/types/accessControl';
import { type RulerRuleGroupDTO } from 'app/types/unified-alerting-dto';

import * as dataSourcesForRulesModule from '../hooks/useDataSourcesForRules';
import { setupMswServer } from '../mockApi';
import { grantUserPermissions } from '../mocks';
import { grafanaRulerNamespace } from '../mocks/grafanaRulerApi';
import { installControllableIntersectionObserver } from '../mocks/intersectionObserver';
import {
  setFolderAccessControl,
  setGrafanaPromRules,
  setGrafanaRulerRuleGroupResolver,
  setPrometheusRules,
  setUpdateGrafanaRulerRuleNamespaceResolver,
} from '../mocks/server/configure';
import { alertingFactory } from '../mocks/server/db';
import { RuleSource, type RulesFilter } from '../search/rulesSearchParser';
import { setupDataSources } from '../testSetup/datasources';
import { setupPrometheusAlertingPlugin } from '../testSetup/prometheusAlertingPlugin';
import { SupportedPlugin } from '../types/pluginBridges';
import { rulerRuleType } from '../utils/rules';

import { FilterView } from './FilterView';

jest.mock('@grafana/assistant', () => ({
  useAssistant: () => ({ isAvailable: false, openAssistant: jest.fn() }),
}));

setPluginLinksHook(() => ({ links: [], isLoading: false }));
setPluginComponentsHook(() => ({ components: [], isLoading: false }));
const returnToPrevious = jest.fn();
setReturnToPreviousHook(() => returnToPrevious);

grantUserPermissions([AccessControlAction.AlertingRuleExternalRead]);

jest.mock('../hooks/useDataSourcesForRules', () => makeSpyable('../hooks/useDataSourcesForRules'));

setupMswServer();

const mimirGroups = alertingFactory.prometheus.group.buildList(5000, {
  file: 'test-mimir-namespace',
  rules: alertingFactory.prometheus.rule.buildList(3, undefined, { transient: { namePrefix: 'mimir' } }),
});
alertingFactory.prometheus.group.rewindSequence();
const prometheusGroups = alertingFactory.prometheus.group.buildList(200, {
  file: 'test-prometheus-namespace',
  rules: alertingFactory.prometheus.rule.buildList(3, undefined, { transient: { namePrefix: 'prometheus' } }),
});

const mimirDs = alertingFactory.dataSource.build({ name: 'Mimir', uid: 'mimir' });
const prometheusDs = alertingFactory.dataSource.build({ name: 'Prometheus', uid: 'prometheus' });

beforeEach(() => {
  returnToPrevious.mockClear();
  setPrometheusRules(mimirDs, mimirGroups);
  setPrometheusRules(prometheusDs, prometheusGroups);
});

// The global IntersectionObserver mock in public/test/jest-setup.ts auto-fires
// isIntersecting on observe(), which would cause runaway pagination here. Install
// a controllable mock that only fires when enterNode() is called.
const io = installControllableIntersectionObserver();

describe('RuleList - FilterView', () => {
  it('should render multiple pages of results', async () => {
    render(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);

    await loadMoreResults();
    const onePageResults = await screen.findAllByRole('treeitem');
    // FilterView loads rules in batches so it can load more than 100 rules for one page
    expect(onePageResults.length).toBeGreaterThanOrEqual(100);

    await loadMoreResults();
    const twoPageResults = await screen.findAllByRole('treeitem');
    expect(twoPageResults.length).toBeGreaterThanOrEqual(200);
    expect(twoPageResults.length).toBeGreaterThan(onePageResults.length);
  });

  it('should wait for the rules source list before it loads the first page', async () => {
    render(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);

    expect(screen.getAllByTestId('alert-rule-list-item-loader')).toHaveLength(2);
    expect(screen.queryByTestId('load-more-helper')).not.toBeInTheDocument();
    // There is no search to cancel yet.
    expect(screen.queryByRole('button', { name: 'Cancel search' })).not.toBeInTheDocument();

    await loadMoreResults();
    expect(await screen.findAllByRole('treeitem')).not.toHaveLength(0);
  });

  it('should keep the results of a running search when the data source cache refreshes', async () => {
    render(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);
    await loadMoreResults();
    const resultCount = screen.getAllByRole('treeitem').length;

    act(() => {
      // eslint-disable-next-line @grafana/no-config-datasources
      setupDataSources(...Object.values(config.datasources));
    });

    expect(screen.getAllByRole('treeitem')).toHaveLength(resultCount);
    await screen.findByTestId('load-more-helper');
  });

  it('should not wait for the rules source list when the search only uses Grafana-managed rules', async () => {
    render(<FilterView filterState={getFilter({ ruleSource: RuleSource.Grafana })} />);

    expect(screen.getByTestId('load-more-helper')).toBeInTheDocument();
    await loadMoreResults();
  });

  it('should say that data source-managed rules are missing when the data source list fails', async () => {
    const listSpy = jest
      .spyOn(dataSourcesForRulesModule, 'useDataSourcesForRules')
      .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

    render(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);

    expect(screen.getByText('Could not load the data source list')).toBeInTheDocument();
    await loadMoreResults();
    expect(screen.queryByText(/^mimir/)).not.toBeInTheDocument();

    listSpy.mockRestore();
  });

  it('should keep the data source list warning when no rules match', async () => {
    const listSpy = jest
      .spyOn(dataSourcesForRulesModule, 'useDataSourcesForRules')
      .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

    render(<FilterView filterState={getFilter({ freeFormWords: ['no-rule-has-this-name'] })} />);

    await loadMoreResults();
    expect(await screen.findByText('No matching rules found')).toBeInTheDocument();
    expect(screen.getByText('Could not load the data source list')).toBeInTheDocument();

    listSpy.mockRestore();
  });

  it('should keep the data source list warning for a search that started without the list', async () => {
    const listSpy = jest
      .spyOn(dataSourcesForRulesModule, 'useDataSourcesForRules')
      .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

    const { rerender } = render(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);
    await loadMoreResults();

    // A later retry of the list succeeds, but the running search still has no data source-managed rules sources.
    listSpy.mockReturnValue({ items: [], isLoading: false });
    rerender(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);

    expect(screen.getByText('Could not load the data source list')).toBeInTheDocument();
    listSpy.mockRestore();
  });

  it('should not show the data source list warning for a search that only uses Grafana-managed rules', async () => {
    const listSpy = jest
      .spyOn(dataSourcesForRulesModule, 'useDataSourcesForRules')
      .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

    render(<FilterView filterState={getFilter({ ruleSource: RuleSource.Grafana })} />);
    await loadMoreResults();

    expect(screen.queryByText('Could not load the data source list')).not.toBeInTheDocument();
    listSpy.mockRestore();
  });

  it('should filter results by group and rule name ', async () => {
    render(
      <FilterView
        filterState={getFilter({
          dataSourceNames: ['Mimir'],
          groupName: 'test-group-4501',
          ruleName: 'mimir-test-rule-1',
        })}
      />
    );

    await loadMoreResults();

    const matchingRule = await screen.findByRole('treeitem', {
      name: /mimir-test-rule-1/,
    });

    expect(matchingRule).toHaveTextContent('mimir-test-rule-1');
    expect(matchingRule).toHaveTextContent('test-mimir-namespace');
    expect(matchingRule).toHaveTextContent('test-group-4501');
    expect(await screen.findByText(/No more results/)).toBeInTheDocument();
  });

  it('should display rules from multiple datasources', async () => {
    render(<FilterView filterState={getFilter({ groupName: 'test-group-123', ruleName: 'test-rule-3' })} />);

    await loadMoreResults();

    // Fuzzy search for 'test-group-123' matches:
    // Mimir: 15 groups (123, 1123, 1230-1239, 2123, 3123, 4123)
    // Prometheus: 1 group (123)
    const matchingMimirRules = await screen.findAllByRole('treeitem', {
      name: /mimir-test-rule-3/,
    });
    const matchingPrometheusRule = await screen.findByRole('treeitem', {
      name: /prometheus-test-rule-3/,
    });

    // Mimir: 15 groups × 1 rule each = 15 rules
    // Prometheus: 1 group × 1 rule = 1 rule
    expect(matchingMimirRules).toHaveLength(15);
    expect(matchingPrometheusRule).toBeInTheDocument();

    expect(await screen.findByText(/No more results/)).toBeInTheDocument();
  });

  it('should display empty state when no rules are found', async () => {
    render(<FilterView filterState={getFilter({ groupName: 'non-existing-group' })} />);

    await loadMoreResults();

    expect(await screen.findByText(/No matching rules found/)).toBeInTheDocument();
  });

  it('should render group names as clickable links', async () => {
    render(
      <FilterView
        filterState={getFilter({
          dataSourceNames: ['Mimir'],
          groupName: 'test-group-4501',
          ruleName: 'mimir-test-rule-1',
        })}
      />
    );

    await loadMoreResults();

    const groupLink = await screen.findByRole('link', {
      name: 'test-group-4501',
    });

    expect(groupLink).toBeInTheDocument();
    expect(groupLink).toHaveAttribute(
      'href',
      '/alerting/mimir/namespaces/test-mimir-namespace/groups/test-group-4501/view'
    );
  });
});

describe('RuleList - FilterView rule deletion', () => {
  const folder = { uid: grafanaRulerNamespace.uid, title: grafanaRulerNamespace.name };
  const [ruleToDelete, ruleToKeep] = alertingFactory.ruler.grafana.alertingRule.buildList(2).map((rule, index) => ({
    ...rule,
    grafana_alert: {
      ...rule.grafana_alert,
      title: index === 0 ? 'Rule to delete' : 'Rule to keep',
      namespace_uid: folder.uid,
      rule_group: 'delete-group',
    },
  }));

  beforeEach(() => {
    grantUserPermissions([
      AccessControlAction.AlertingRuleExternalRead,
      AccessControlAction.AlertingRuleRead,
      AccessControlAction.AlertingRuleUpdate,
      AccessControlAction.AlertingRuleDelete,
    ]);
    setFolderAccessControl({
      [AccessControlAction.AlertingRuleRead]: true,
      [AccessControlAction.AlertingRuleUpdate]: true,
      [AccessControlAction.AlertingRuleDelete]: true,
    });

    // The ruler and the Prometheus endpoint share one group, like Grafana's own store does.
    let rulerGroup: RulerRuleGroupDTO = { name: 'delete-group', interval: '1m', rules: [ruleToDelete, ruleToKeep] };
    const servePromGroup = () =>
      setGrafanaPromRules([
        alertingFactory.prometheus.grafana.group.inFolder(folder.title, folder.uid).build({
          name: rulerGroup.name,
          rules: rulerGroup.rules.filter(rulerRuleType.grafana.rule).map((rule) =>
            alertingFactory.prometheus.grafana.alertingRule.build({
              uid: rule.grafana_alert.uid,
              name: rule.grafana_alert.title,
              folderUid: folder.uid,
            })
          ),
        }),
      ]);

    servePromGroup();
    setGrafanaRulerRuleGroupResolver(() => HttpResponse.json(rulerGroup, { status: 202 }));
    setUpdateGrafanaRulerRuleNamespaceResolver(async ({ request }) => {
      rulerGroup = await request.json();
      servePromGroup();
      return HttpResponse.json({ message: 'rule group updated successfully' }, { status: 202 });
    });
  });

  it('should remove a deleted rule from the results', async () => {
    const { user } = render(<FilterView filterState={getFilter({ ruleSource: RuleSource.Grafana })} />);
    await loadMoreResults();

    const deletedRow = await screen.findByRole('treeitem', { name: /Rule to delete/ });
    await user.click(within(deletedRow).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: /delete/i }));
    await user.click(await screen.findByRole('button', { name: 'Yes, delete' }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Yes, delete' })).not.toBeInTheDocument();
    });

    await waitFor(() => {
      expect(screen.queryByRole('treeitem', { name: /Rule to delete/ })).not.toBeInTheDocument();
    });
    // The search runs again from its first page.
    await loadMoreResults();
    expect(screen.getByRole('treeitem', { name: /Rule to keep/ })).toBeInTheDocument();
    expect(screen.queryByRole('treeitem', { name: /Rule to delete/ })).not.toBeInTheDocument();
  });
});

async function loadMoreResults() {
  // The helper renders once the rules source list loads.
  io.enterNode(await screen.findByTestId('load-more-helper'));
  await waitForElementToBeRemoved(screen.queryAllByTestId('alert-rule-list-item-loader'));
}

function getFilter(overrides: Partial<RulesFilter> = {}): RulesFilter {
  return {
    dataSourceNames: [],
    freeFormWords: [],
    labels: [],
    ...overrides,
  };
}

describe('RuleList - FilterView with the Prometheus Alerting plugin', () => {
  setupPrometheusAlertingPlugin();

  it('leaves data source managed rules out and says where they went', async () => {
    render(<FilterView filterState={getFilter({ dataSourceNames: ['Mimir'] })} />);

    expect(await screen.findByRole('link', { name: /view rules in prometheus alerting/i })).toHaveAttribute(
      'href',
      `/a/${SupportedPlugin.PrometheusAlerting}/rules`
    );

    // The only data source in the filter is one the plugin owns, so nothing is left to list.
    await loadMoreResults();
    expect(screen.queryAllByRole('treeitem')).toHaveLength(0);
  });

  it('offers to run the same search in the plugin when nothing matched', async () => {
    const { user } = render(<FilterView filterState={getFilter({ groupName: 'non-existing-group' })} />);

    await loadMoreResults();

    expect(await screen.findByText(/No matching rules found/)).toBeInTheDocument();
    const link = screen.getByRole('link', { name: /search data source managed rules/i });
    expect(link).toHaveAttribute('href', `/a/${SupportedPlugin.PrometheusAlerting}/rules`);
    link.addEventListener('click', (event) => event.preventDefault());
    await user.click(link);
    expect(returnToPrevious).toHaveBeenCalledWith('Alert rules');
  });
});
