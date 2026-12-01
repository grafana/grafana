import { HttpResponse, http } from 'msw';
import { fireEvent, render, screen, waitForElementToBeRemoved } from 'test/test-utils';

import { mockBoundingClientRect } from '@grafana/test-utils';
import server from '@grafana/test-utils/server';

import { setupMswServer } from '../../mockApi';

import { LegacyGroupsView } from './LegacyGroupsView';

setupMswServer();

interface PromRule {
  uid: string;
  name: string;
  type: 'alerting' | 'recording';
  provenance?: string;
  labels?: Record<string, string>;
}

interface PromGroup {
  name: string;
  folderUid: string;
  file: string;
  interval: number;
  rules: PromRule[];
}

/**
 * The stack-wide Prometheus rules listing, with the server's word-in-order search on group names and folder paths,
 * sorted by folder path as with alertingRuleGroupSortByFolderFullpath. It pages by `groupsPerPage` groups, standing
 * in for the server's rule limit.
 */
function prometheusRulesHandler(getGroups: () => PromGroup[], groupsPerPage = Infinity) {
  return http.get('/api/prometheus/grafana/api/v1/rules', ({ request }) => {
    const params = new URL(request.url).searchParams;
    const groupSearch = params.get('search.rule_group');
    const groups = [...getGroups()]
      .sort((a, b) => Number(a.file > b.file) - Number(a.file < b.file))
      .filter(
        (group) =>
          (!groupSearch || (!group.name.startsWith('no_group_for_rule_') && matchesWords(group.name, groupSearch))) &&
          matchesWords(group.file, params.get('search.folder') ?? '')
      );
    const start = Number(params.get('group_next_token') ?? 0);
    const end = start + groupsPerPage;
    return HttpResponse.json({
      status: 'success',
      data: { groups: groups.slice(start, end), groupNextToken: end < groups.length ? String(end) : undefined },
    });
  });
}

function matchesWords(text: string, search: string) {
  let from = 0;
  for (const word of search.toLowerCase().split(/\s+/).filter(Boolean)) {
    const index = text.toLowerCase().indexOf(word, from);
    if (index === -1) {
      return false;
    }
    from = index + word.length;
  }
  return true;
}

function promGroup(file: string, folderUid: string, name: string, rules: Array<Partial<PromRule>>): PromGroup {
  return {
    name,
    folderUid,
    file,
    interval: 60,
    rules: rules.map((rule, index) => ({
      uid: `${folderUid}-${name}-${index}`,
      name: 'Rule',
      type: 'alerting',
      ...rule,
    })),
  };
}

describe('LegacyGroupsView', () => {
  beforeAll(() => {
    // jsdom has no layout: every row and the list measure 40px, so the virtual list shows about a dozen rows.
    mockBoundingClientRect({ height: 40, width: 800 });
  });

  it("lists folders that hold groups with alert rules in the server's order, with the parent path", async () => {
    server.use(
      prometheusRulesHandler(() => [
        promGroup('Zeta', 'zeta', 'latency', [{}]),
        promGroup('Alpha', 'alpha', 'recording-only', [{ type: 'recording' }]),
        promGroup('Platform/db', 'platform-db', 'disk', [{}, { type: 'recording' }]),
        promGroup('Platform', 'platform', 'no_group_for_rule_x', [{}]),
        promGroup('Platform', 'platform', 'cpu', [{}]),
        promGroup('Teams\\/Ops', 'teams-ops', 'pager', [{}]),
      ])
    );

    render(<LegacyGroupsView />);

    expect(await screen.findByRole('link', { name: 'Zeta' })).toBeInTheDocument();
    const folderLinks = screen.getAllByRole('link').map((link) => link.textContent);
    expect(folderLinks).toEqual(['Platform', 'db', 'Teams/Ops', 'Zeta']);
    expect(screen.getByRole('link', { name: 'db' }).closest('li')).toHaveTextContent('dbPlatform');
  });

  it('renders only the rows in view and loads the next page when the end of the list scrolls into view', async () => {
    const titles = Array.from({ length: 30 }, (_, index) => `Folder ${String(index).padStart(2, '0')}`);
    server.use(
      prometheusRulesHandler(
        () => [...titles, 'Zeta'].map((title) => promGroup(title, title, 'cpu', [{}])),
        titles.length
      )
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
    server.use(prometheusRulesHandler(() => groups.map((name) => promGroup('Alpha', 'alpha', name, [{}]))));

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
    server.use(
      http.get('/api/prometheus/grafana/api/v1/rules', ({ request }) => {
        if (new URL(request.url).searchParams.has('group_next_token') && !nextPageFailed) {
          nextPageFailed = true;
          return HttpResponse.json({ status: 'error', error: 'unavailable' }, { status: 503 });
        }
        return undefined;
      }),
      prometheusRulesHandler(
        () => [...titles, 'Zeta'].map((title) => promGroup(title, title, 'cpu', [{}])),
        titles.length
      )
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
    server.use(
      prometheusRulesHandler(() => [
        promGroup('Alpha', 'alpha', 'cpu usage', [{}]),
        promGroup('Beta', 'beta', 'memory', [{}]),
      ])
    );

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
    server.use(prometheusRulesHandler(() => [promGroup('Users', 'users', 'cpu', [{}])]));

    const { user } = render(<LegacyGroupsView />);
    await screen.findByRole('link', { name: 'Users' });
    await user.type(screen.getByRole('textbox', { name: 'Search by group name' }), 'users');

    expect(await screen.findByText('Looking for a folder? Use the folder filter.')).toBeInTheDocument();
  });

  it('says there are no groups with alert rules when only recording-rule groups exist', async () => {
    server.use(prometheusRulesHandler(() => [promGroup('Alpha', 'alpha', 'recording-only', [{ type: 'recording' }])]));

    render(<LegacyGroupsView />);

    expect(await screen.findByText('No legacy groups with alert rules')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Alpha' })).not.toBeInTheDocument();
  });

  it('shows how many groups each folder holds', async () => {
    server.use(
      prometheusRulesHandler(() => [
        promGroup('Alpha', 'alpha', 'cpu', [{}]),
        promGroup('Alpha', 'alpha', 'memory', [{}]),
        promGroup('Beta', 'beta', 'disk', [{}]),
      ])
    );

    render(<LegacyGroupsView />);

    expect((await screen.findByRole('link', { name: 'Alpha' })).closest('li')).toHaveTextContent('2 groups');
    expect(screen.getByRole('link', { name: 'Beta' }).closest('li')).toHaveTextContent('1 group');
  });

  it('filters by folder path on the server and says when nothing matches', async () => {
    server.use(
      prometheusRulesHandler(() => [
        promGroup('Platform/db', 'platform-db', 'disk', [{}]),
        promGroup('Teams', 'teams', 'pager', [{}]),
      ])
    );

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
    server.use(
      prometheusRulesHandler(() => [
        promGroup('Accounts us-east', 'us-east', 'cache-hit-ratio', [{}]),
        promGroup('Accounts eu-west', 'eu-west', 'cpu', [{}]),
      ])
    );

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
    server.use(
      prometheusRulesHandler(() => [
        promGroup('Platform', 'platform', 'all-provisioned', [{ provenance: 'file' }, { provenance: 'api' }]),
        promGroup('Platform', 'platform', 'mixed', [{ provenance: 'file' }, plugin, plugin, {}]),
        promGroup('Platform', 'platform', 'plugin-only', [plugin, { ...plugin, provenance: 'api' }]),
      ])
    );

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
});
