import { HttpResponse, http } from 'msw';
import { fireEvent, render, screen, waitForElementToBeRemoved, within } from 'test/test-utils';

import { type AlertRule, type RuleSequence } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { selectors } from '@grafana/e2e-selectors';
import { mockBoundingClientRect } from '@grafana/test-utils';
import server from '@grafana/test-utils/server';
import { AppNotificationList } from 'app/core/components/AppNotifications/AppNotificationList';

import { setupMswServer } from '../../mockApi';
import { setGrafanaPromRules } from '../../mocks/server/configure';
import { alertingFactory } from '../../mocks/server/db';
import { RULE_SEQUENCE_SEARCH_URL } from '../../mocks/server/handlers/k8s/ruleSequences.k8s';
import { K8sAnnotations, K8sLabels } from '../../utils/k8s/constants';
import { alertRuleFactory, folderFactory } from '../mocks/factories';
import { getRuleSequenceSearchHandler } from '../mocks/handlers';
import { setupRuleListBackend } from '../mocks/ruleListBackend';

import { LegacyGroupsView } from './LegacyGroupsView';

setupMswServer();

const {
  group: promGroup,
  alertingRule: promRule,
  recordingRule: promRecordingRule,
} = alertingFactory.prometheus.grafana;

const platform = folderFactory.build({ metadata: { name: 'platform' }, spec: { title: 'Platform' } });
const existingCpuFolder = folderFactory
  .inFolder('platform')
  .build({ metadata: { name: 'existing-cpu' }, spec: { title: 'cpu' } });

function cpuRule(name: string, title: string, metadata: AlertRule['metadata'] = {}) {
  return alertRuleFactory
    .inFolder('platform')
    .build({ metadata: { name, labels: { [K8sLabels.Group]: 'cpu' }, ...metadata }, spec: { title } });
}

function provisioned(provenance: string): AlertRule['metadata'] {
  return { annotations: { [K8sAnnotations.Provenance]: provenance } };
}

function setupCpuGroup(rules: AlertRule[], { folders = [platform], readOnlyFolders = [] as string[] } = {}) {
  return setupRuleListBackend({ folders, alertRules: rules, writable: true, readOnlyFolders });
}

async function expandPlatform() {
  const view = render(
    <>
      <AppNotificationList />
      <LegacyGroupsView />
    </>
  );
  await view.user.click(await screen.findByRole('button', { name: 'Expand Platform' }));
  return view;
}

async function convertCpu(user: ReturnType<typeof render>['user']) {
  await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));
  const dialog = await screen.findByRole('dialog');
  await user.click(await within(dialog).findByRole('button', { name: 'Convert' }));
  return dialog;
}

function findSuccessToast() {
  return screen.findByTestId(selectors.components.Alert.alertV2('success'));
}

describe('LegacyGroupsView', () => {
  beforeAll(() => {
    // jsdom has no layout: every row and the list measure 40px, so the virtual list shows about a dozen rows.
    mockBoundingClientRect({ height: 40, width: 800 });
  });

  it("lists every folder that holds a group, recording-only ones too, in the server's order, with the parent path", async () => {
    // In the server's order: by folder path, so a subfolder follows its parent.
    setGrafanaPromRules([
      promGroup.inFolder('Alpha', 'alpha').build({ name: 'recording-only', rules: [promRecordingRule.build()] }),
      promGroup.inFolder('Platform', 'platform').build({ name: 'no_group_for_rule_x' }),
      promGroup.inFolder('Platform', 'platform').build({ name: 'cpu' }),
      promGroup
        .inFolder('Platform/db', 'platform-db')
        .build({ name: 'disk', rules: [promRule.build(), promRecordingRule.build()] }),
      promGroup.inFolder('Teams\\/Ops', 'teams-ops').build({ name: 'pager' }),
      promGroup.inFolder('Zeta', 'zeta').build({ name: 'latency' }),
    ]);

    render(<LegacyGroupsView />);

    expect(await screen.findByRole('link', { name: 'Zeta' })).toBeInTheDocument();
    const folderLinks = screen.getAllByRole('link').map((link) => link.textContent);
    expect(folderLinks).toEqual(['Alpha', 'Platform', 'db', 'Teams/Ops', 'Zeta']);
    expect(screen.getByRole('link', { name: 'db' }).closest('li')).toHaveTextContent('dbPlatform');
  });

  it('renders only the rows in view and loads the next page when the end of the list scrolls into view', async () => {
    const titles = Array.from({ length: 30 }, (_, index) => `Folder ${String(index).padStart(2, '0')}`);
    setGrafanaPromRules(
      [...titles, 'Zeta'].map((title) => promGroup.inFolder(title, title).build({ name: 'cpu' })),
      { groupsPerPage: titles.length }
    );

    render(<LegacyGroupsView />);

    expect(await screen.findByRole('link', { name: 'Folder 00' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Folder 29' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Zeta' })).not.toBeInTheDocument();

    const list = screen.getByRole('list', { name: 'Legacy evaluation groups by folder' });
    fireEvent.scroll(list.parentElement!, { target: { scrollTop: 40 * 30 } });

    expect(await screen.findByRole('link', { name: 'Zeta' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Folder 29' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Folder 00' })).not.toBeInTheDocument();
  });

  it('keeps a group open after it scrolls out of view and back', async () => {
    const groups = Array.from({ length: 30 }, (_, index) => `group-${String(index).padStart(2, '0')}`);
    setGrafanaPromRules(groups.map((name) => promGroup.inFolder('Alpha', 'alpha').build({ name, rules: [] })));

    const { user } = render(<LegacyGroupsView />);

    await user.click(await screen.findByRole('button', { name: 'Expand Alpha' }));
    await user.click(screen.getByRole('button', { name: 'Show rules in group-00' }));

    const scrollArea = screen.getByRole('list', { name: 'Legacy evaluation groups by folder' }).parentElement!;
    fireEvent.scroll(scrollArea, { target: { scrollTop: 40 * 30 } });
    expect(await screen.findByRole('button', { name: 'Show rules in group-29' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /rules in group-00/ })).not.toBeInTheDocument();

    fireEvent.scroll(scrollArea, { target: { scrollTop: 0 } });
    expect(await screen.findByRole('button', { name: 'Hide rules in group-00' })).toBeInTheDocument();
  });

  it('offers to load the next page again when it fails, and loads it on retry', async () => {
    const titles = Array.from({ length: 30 }, (_, index) => `Folder ${String(index).padStart(2, '0')}`);
    let nextPageFailed = false;
    setGrafanaPromRules(
      [...titles, 'Zeta'].map((title) => promGroup.inFolder(title, title).build({ name: 'cpu' })),
      { groupsPerPage: titles.length }
    );
    server.use(
      http.get('/api/prometheus/grafana/api/v1/rules', ({ request }) => {
        if (new URL(request.url).searchParams.has('group_next_token') && !nextPageFailed) {
          nextPageFailed = true;
          return HttpResponse.json({ status: 'error', error: 'unavailable' }, { status: 503 });
        }
        return undefined;
      })
    );

    const { user } = render(<LegacyGroupsView />);

    expect(await screen.findByRole('link', { name: 'Folder 00' })).toBeInTheDocument();
    const list = screen.getByRole('list', { name: 'Legacy evaluation groups by folder' });
    fireEvent.scroll(list.parentElement!, { target: { scrollTop: 40 * 30 } });

    expect(await screen.findByText('Failed to load more results')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('link', { name: 'Zeta' })).toBeInTheDocument();
  });

  it('searches group names on the server', async () => {
    setGrafanaPromRules([
      promGroup.inFolder('Alpha', 'alpha').build({ name: 'cpu usage' }),
      promGroup.inFolder('Beta', 'beta').build({ name: 'memory' }),
    ]);

    const { user } = render(<LegacyGroupsView />);
    await screen.findByRole('link', { name: 'Beta' });
    await user.type(screen.getByRole('textbox', { name: 'Search by group name' }), 'CPU');

    // The full list goes while the search loads, then only the match comes back.
    await waitForElementToBeRemoved(() => screen.queryByRole('link', { name: 'Beta' }));
    // Folders stay collapsed during a search too; the match is one click away.
    await user.click(await screen.findByRole('button', { name: 'Expand Alpha' }));
    expect(screen.getByRole('button', { name: 'Show rules in cpu usage' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Beta' })).not.toBeInTheDocument();
  });

  it('points to the folder filter when a group-name search matches nothing', async () => {
    setGrafanaPromRules([promGroup.inFolder('Users', 'users').build({ name: 'cpu' })]);

    const { user } = render(<LegacyGroupsView />);
    await screen.findByRole('link', { name: 'Users' });
    await user.type(screen.getByRole('textbox', { name: 'Search by group name' }), 'users');

    expect(await screen.findByText('Looking for a folder? Use the folder filter.')).toBeInTheDocument();
  });

  it('shows how many groups each folder holds', async () => {
    setGrafanaPromRules([
      promGroup.inFolder('Alpha', 'alpha').build({ name: 'cpu' }),
      promGroup.inFolder('Alpha', 'alpha').build({ name: 'memory' }),
      promGroup.inFolder('Beta', 'beta').build({ name: 'disk' }),
    ]);

    render(<LegacyGroupsView />);

    expect((await screen.findByRole('link', { name: 'Alpha' })).closest('li')).toHaveTextContent('2 groups');
    expect(screen.getByRole('link', { name: 'Beta' }).closest('li')).toHaveTextContent('1 group');
  });

  it('filters by folder path on the server and says when nothing matches', async () => {
    setGrafanaPromRules([
      promGroup.inFolder('Platform/db', 'platform-db').build({ name: 'disk' }),
      promGroup.inFolder('Teams', 'teams').build({ name: 'pager' }),
    ]);

    const { user } = render(<LegacyGroupsView />);
    await screen.findByRole('link', { name: 'Teams' });
    const folderFilter = screen.getByRole('textbox', { name: 'Filter by folder' });
    await user.type(folderFilter, 'platform db');

    await waitForElementToBeRemoved(() => screen.queryByRole('link', { name: 'Teams' }));
    expect(await screen.findByRole('link', { name: 'db' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Teams' })).not.toBeInTheDocument();

    await user.type(folderFilter, ' nothing');
    expect(await screen.findByText('No groups match')).toBeInTheDocument();
  });

  it('sends search text with regex characters unescaped', async () => {
    setGrafanaPromRules([
      promGroup.inFolder('Accounts us-east', 'us-east').build({ name: 'cache-hit-ratio' }),
      promGroup.inFolder('Accounts eu-west', 'eu-west').build({ name: 'cpu' }),
    ]);

    const { user } = render(<LegacyGroupsView />);
    await screen.findByRole('link', { name: 'Accounts eu-west' });
    await user.type(screen.getByRole('textbox', { name: 'Filter by folder' }), 'us-east');
    await user.type(screen.getByRole('textbox', { name: 'Search by group name' }), 'hit-ratio');

    await waitForElementToBeRemoved(() => screen.queryByRole('link', { name: 'Accounts eu-west' }));
    await user.click(await screen.findByRole('button', { name: 'Expand Accounts us-east' }));
    expect(screen.getByRole('button', { name: 'Show rules in cache-hit-ratio' })).toBeInTheDocument();
  });

  it('labels a group by how many of its rules are provisioned or managed by a plugin', async () => {
    const plugin = { labels: { __grafana_origin: 'plugin/grafana-slo-app' } };
    setGrafanaPromRules([
      promGroup.inFolder('Platform', 'platform').build({
        name: 'all-provisioned',
        rules: [promRule.build({ provenance: 'file' }), promRule.build({ provenance: 'api' })],
      }),
      promGroup.inFolder('Platform', 'platform').build({
        name: 'mixed',
        rules: [
          promRule.build({ provenance: 'file' }),
          promRule.build(plugin),
          promRule.build(plugin),
          promRule.build(),
        ],
      }),
      promGroup.inFolder('Platform', 'platform').build({
        name: 'plugin-only',
        rules: [promRule.build(plugin), promRule.build({ ...plugin, provenance: 'api' })],
      }),
    ]);

    const { user } = render(<LegacyGroupsView />);
    await user.click(await screen.findByRole('button', { name: 'Expand Platform' }));

    const row = (group: string) => screen.getByRole('button', { name: `Show rules in ${group}` }).closest('li');
    expect(row('all-provisioned')).toHaveTextContent('Provisioned');
    expect(row('mixed')).toHaveTextContent('1 provisioned');
    expect(row('mixed')).toHaveTextContent('2 plugin-managed');
    // A provisioned plugin rule counts once, as the plugin's.
    expect(row('plugin-only')).toHaveTextContent('Plugin');
    expect(row('plugin-only')).not.toHaveTextContent('provisioned');
  });
  it('keeps provisioned and sequenced rules in the group and moves the rest into the new subfolder', async () => {
    setupCpuGroup([
      cpuRule('a', 'High CPU'),
      cpuRule('b', 'CPU steal', provisioned('api')),
      cpuRule('c', 'CPU throttling'),
      cpuRule('d', 'CPU imported', provisioned('converted_prometheus')),
    ]);
    server.use(
      getRuleSequenceSearchHandler([
        {
          metadata: { name: 'seq' },
          spec: { recordingRules: [], alertingRules: [{ name: 'c' }], trigger: { interval: '1m' } },
        } as unknown as RuleSequence,
      ])
    );

    const { user, unmount } = await expandPlatform();
    expect(await screen.findByText('2 provisioned')).toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText(/Rules move into a new folder/)).toHaveTextContent(
      'Rules move into a new folder, Platform / cpu.'
    );
    const moves = within(dialog).getByRole('list', { name: 'Moves (1)' });
    expect(within(moves).getByText('High CPU')).toBeInTheDocument();
    const stays = within(dialog).getByRole('list', { name: 'Stays in the group (3)' });
    expect(within(stays).getByText('CPU steal').closest('li')).toHaveTextContent('Provisioned');
    expect(within(stays).getByText('CPU throttling').closest('li')).toHaveTextContent('In a rule sequence');
    expect(within(stays).getByText('CPU imported').closest('li')).toHaveTextContent(
      'Evaluated in order with its imported group'
    );

    await user.click(within(dialog).getByRole('button', { name: 'Convert' }));
    const toast = await findSuccessToast();
    expect(toast).toHaveTextContent('Moved 1 rule to Platform / cpu');
    expect(within(toast).getByRole('link', { name: 'Open folder' })).toHaveAttribute(
      'href',
      '/dashboards/f/new-folder-1/cpu/alerting'
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('3 alert rules')).toBeInTheDocument();

    // A fresh load shows what the server kept: the moved rule lost its group label.
    unmount();
    const reloaded = await expandPlatform();
    await reloaded.user.click(await screen.findByRole('button', { name: 'Show rules in cpu' }));
    const remaining = screen.getByRole('list', { name: 'Rules in cpu' });
    expect(within(remaining).getByText('CPU steal')).toBeInTheDocument();
    expect(within(remaining).queryByText('High CPU')).not.toBeInTheDocument();
    // The new subfolder holds only the ungrouped rule, so it isn't listed.
    expect(screen.queryByRole('button', { name: 'Expand cpu' })).not.toBeInTheDocument();
  });

  it('lists only the rules still in the group when the drawer opens', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU'), cpuRule('b', 'CPU steal')]);
    const { user } = await expandPlatform();
    expect(await screen.findByText('2 alert rules')).toBeInTheDocument();

    backend.alertRules[1] = cpuRule('b', 'CPU steal', { labels: { [K8sLabels.Group]: 'other' } });
    await user.click(screen.getByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    const moves = await within(dialog).findByRole('list', { name: 'Moves (1)' });
    expect(within(moves).getByText('High CPU')).toBeInTheDocument();
    expect(within(dialog).queryByText('CPU steal')).not.toBeInTheDocument();
  });

  it('says the group is empty when its rules are gone by the time the drawer opens', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU')]);
    const { user } = await expandPlatform();
    expect(await screen.findByText('1 alert rule')).toBeInTheDocument();

    backend.alertRules.length = 0;
    await user.click(screen.getByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('This group has no rules any more')).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Convert' })).toBeDisabled();
    expect(within(dialog).queryByText('This can’t be undone')).not.toBeInTheDocument();
    expect(within(dialog).queryByRole('list', { name: 'Moves (0)' })).not.toBeInTheDocument();
  });

  it('moves the rules into an existing folder of the same name instead of creating one', async () => {
    setupCpuGroup([cpuRule('a', 'High CPU')], { folders: [platform, existingCpuFolder] });

    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('Platform / cpu already exists')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Convert' }));

    expect(within(await findSuccessToast()).getByRole('link', { name: 'Open folder' })).toHaveAttribute(
      'href',
      '/dashboards/f/existing-cpu/cpu/alerting'
    );
  });

  it('stops without saving a rule that was moved out of the group after the drawer opened', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU'), cpuRule('b', 'CPU steal')]);
    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByRole('list', { name: 'Moves (2)' });

    backend.alertRules[1] = cpuRule('b', 'CPU steal', { labels: { [K8sLabels.Group]: 'other' } });
    await user.click(within(dialog).getByRole('button', { name: 'Convert' }));

    expect(
      await within(dialog).findByText(
        'CPU steal was moved out of the group after this drawer opened, so it wasn’t moved. Close the drawer to see the group as it is now.'
      )
    ).toBeInTheDocument();
    expect(within(dialog).getByText('1 of 2 rules moved')).toBeInTheDocument();
  });

  it('shows how many rules moved when an update fails, and Retry moves the rest', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU'), cpuRule('b', 'CPU steal')]);
    backend.failNext('ruleUpdate', { ruleName: 'b' });

    const { user } = await expandPlatform();
    const dialog = await convertCpu(user);

    expect(await within(dialog).findByText('1 of 2 rules moved')).toBeInTheDocument();
    expect(within(dialog).getByText('Couldn’t move CPU steal: request failed')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Retry' }));

    expect(await findSuccessToast()).toHaveTextContent('Moved 2 rules to Platform / cpu');
  });

  it('lists the missing fields when the rule quality policy rejects a move', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU'), cpuRule('b', 'CPU steal')]);
    const violation = { title: 'CPU steal', missingFields: [{ field: 'runbook_url', policies: [{ name: 'Basics' }] }] };
    backend.failNext('ruleUpdate', {
      ruleName: 'b',
      status: 400,
      body: {
        message: 'rule rejected',
        details: { causes: [{ reason: 'RuleQualityPolicyViolation', message: JSON.stringify(violation) }] },
      },
    });

    const { user } = await expandPlatform();
    const dialog = await convertCpu(user);

    expect(await within(dialog).findByText('1 of 2 rules moved')).toBeInTheDocument();
    expect(within(dialog).getByText('runbook_url')).toBeInTheDocument();
    expect(within(dialog).queryByText(/Couldn’t move/)).not.toBeInTheDocument();
  });

  it('drops the moved rules from the group when the drawer is closed after a failure', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU'), cpuRule('b', 'CPU steal')]);
    backend.failNext('ruleUpdate', { ruleName: 'b' });

    const { user } = await expandPlatform();
    const dialog = await convertCpu(user);
    expect(await within(dialog).findByText('1 of 2 rules moved')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    expect(await screen.findByText('1 alert rule')).toBeInTheDocument();
  });

  it('offers to reload again when the reload after a conversion fails', async () => {
    const backend = setupCpuGroup([cpuRule('a', 'High CPU')]);

    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByRole('list', { name: 'Moves (1)' });
    backend.failNext('promRules', { status: 503 });
    await user.click(within(dialog).getByRole('button', { name: 'Convert' }));

    expect(await screen.findByText('Failed to load more results')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText('No legacy groups')).toBeInTheDocument();
  });

  it('keeps the rules in the group when the user cannot create rules in the existing subfolder', async () => {
    setupCpuGroup([cpuRule('a', 'High CPU')], {
      folders: [platform, existingCpuFolder],
      readOnlyFolders: ['existing-cpu'],
    });

    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    const stays = await within(dialog).findByRole('list', { name: 'Stays in the group (1)' });
    expect(within(stays).getByText('High CPU').closest('li')).toHaveTextContent('No permission to move');
    expect(within(dialog).getByRole('button', { name: 'Convert' })).toBeDisabled();
  });

  it('keeps the rules in the group when the user cannot create rules in the group folder for the new subfolder', async () => {
    setupCpuGroup([cpuRule('a', 'High CPU')], { readOnlyFolders: ['platform'] });

    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    const stays = await within(dialog).findByRole('list', { name: 'Stays in the group (1)' });
    expect(within(stays).getByText('High CPU').closest('li')).toHaveTextContent('No permission to move');
  });

  it.each([
    {
      origin: 'provisioned',
      rule: { provenance: 'file' },
      tooltip: 'Converting provisioned groups isn’t supported. Change the grouping in your provisioning setup.',
    },
    {
      origin: 'managed by a plugin',
      rule: { labels: { __grafana_origin: 'plugin/grafana-slo-app' } },
      tooltip: 'Converting groups managed by a plugin isn’t supported. The plugin manages their grouping.',
    },
  ])('disables Convert for a group whose rules are all $origin, and says why', async ({ rule, tooltip }) => {
    setGrafanaPromRules([
      promGroup.inFolder('Platform', 'platform').build({ name: 'cpu', rules: [promRule.build(rule)] }),
    ]);

    const { user } = await expandPlatform();
    const convert = await screen.findByRole('button', { name: 'Convert cpu to subfolder' });
    expect(convert).toHaveAttribute('aria-disabled', 'true');

    await user.hover(convert);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(tooltip);
    await user.click(convert);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('puts the drawer buttons before the rule list in keyboard order', async () => {
    setupCpuGroup([cpuRule('a', 'High CPU')]);

    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    const ruleLink = await within(dialog).findByRole('link', { name: 'High CPU' });
    const convert = within(dialog).getByRole('button', { name: 'Convert' });
    expect(convert.compareDocumentPosition(ruleLink) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(dialog).getByText('This can’t be undone')).toBeInTheDocument();
  });

  it('keeps rules in the group when their sequence membership cannot be checked, and says nothing can move', async () => {
    setupCpuGroup([cpuRule('a', 'High CPU')]);
    server.use(
      http.post(RULE_SEQUENCE_SEARCH_URL, () => HttpResponse.json({ message: 'unavailable' }, { status: 500 }))
    );

    const { user } = await expandPlatform();
    await user.click(await screen.findByRole('button', { name: 'Convert cpu to subfolder' }));

    const dialog = await screen.findByRole('dialog');
    const stays = await within(dialog).findByRole('list', { name: 'Stays in the group (1)' });
    expect(within(stays).getByText('High CPU').closest('li')).toHaveTextContent('Couldn’t check rule sequences');
    expect(within(dialog).getByText('None of these rules can move')).toBeInTheDocument();
    expect(within(dialog).queryByText(/Rules move into a new folder/)).not.toBeInTheDocument();
  });
});
