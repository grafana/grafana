import { http, HttpResponse } from 'msw';
import { render, screen, within } from 'test/test-utils';
import { byRole } from 'testing-library-selector';

import { useAssistant } from '@grafana/assistant';
import { selectors } from '@grafana/e2e-selectors';
import { locationService, setPluginComponentsHook, setPluginLinksHook, setReturnToPreviousHook } from '@grafana/runtime';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';
import {
  type GrafanaPromRecordingRuleDTO,
  type GrafanaPromRuleGroupDTO,
  PromRuleType,
} from 'app/types/unified-alerting-dto';

import { mockFolderApi, setupMswServer } from '../mockApi';
import { grantUserPermissions, mockFolder, mockGrafanaPromAlertingRule } from '../mocks';
import { setGrafanaPromRules } from '../mocks/server/configure';
import { NO_GROUP_PREFIX } from '../utils/rules';
import { formatPrometheusDuration } from '../utils/time';

import { GrafanaRuleGroupListItem, PaginatedGrafanaLoader } from './PaginatedGrafanaLoader';

jest.mock('@grafana/assistant', () => ({
  useAssistant: jest.fn(),
  createAssistantContextItem: jest.fn((type, data) => ({ type, ...data })),
}));
const mockUseAssistant = jest.mocked(useAssistant);

setPluginLinksHook(() => ({ links: [], isLoading: false }));
setPluginComponentsHook(() => ({ components: [], isLoading: false }));
setReturnToPreviousHook(() => () => {});

const server = setupMswServer();

const ui = {
  treeItem: byRole('treeitem'),
  groupLink: (name: string | RegExp) => byRole('link', { name }),
  ruleLink: (name: string | RegExp) => byRole('link', { name }),
};

describe('PaginatedGrafanaLoader', () => {
  beforeEach(() => {
    mockUseAssistant.mockReturnValue({
      isLoading: false,
      isAvailable: false,
      openAssistant: jest.fn(),
      closeAssistant: jest.fn(),
      toggleAssistant: jest.fn(),
    });
    grantUserPermissions([AccessControlAction.AlertingRuleRead]);
    mockFolderApi(server).folder('folder-123', mockFolder({ uid: 'folder-123', title: 'TestFolder' }));
  });

  afterEach(() => {
    jest.restoreAllMocks();
    server.resetHandlers();
  });

  it('refreshes the grouped view without navigating after deleting folder rules', async () => {
    jest.spyOn(contextSrv, 'hasRole').mockImplementation((role) => role === 'Admin');
    const group: GrafanaPromRuleGroupDTO = {
      name: 'MyGroup',
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [mockGrafanaPromAlertingRule()],
    };
    setGrafanaPromRules([group]);
    server.use(
      http.delete('/api/ruler/grafana/api/v1/rules/folder-123', () => {
        setGrafanaPromRules([]);
        return HttpResponse.json({ deleted: 1, skipped: 0 });
      })
    );

    const { user } = render(<PaginatedGrafanaLoader />, {
      historyOptions: { initialEntries: ['/alerting/list'] },
    });
    await user.click(await screen.findByRole('button', { name: 'Folder actions' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete all rules' }));
    await user.type(await screen.findByTestId(selectors.pages.ConfirmModal.input), 'Delete');
    await user.click(screen.getByTestId(selectors.pages.ConfirmModal.delete));

    expect(await screen.findByText("You haven't created any rules yet")).toBeInTheDocument();
    expect(ui.groupLink('MyGroup').query()).not.toBeInTheDocument();
    expect(locationService.getLocation().search).toBe('');
  });

  it('should render an ungrouped alerting rule directly without a group wrapper', async () => {
    const grafanaRule = mockGrafanaPromAlertingRule({ name: 'My Alert Rule' });
    const ungroupedGroup: GrafanaPromRuleGroupDTO = {
      name: `${NO_GROUP_PREFIX}test-rule-uid`,
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [grafanaRule],
    };

    render(<GrafanaRuleGroupListItem group={ungroupedGroup} namespaceName="TestFolder" />);

    const treeItem = await ui.treeItem.find();
    expect(within(treeItem).getByRole('link', { name: 'My Alert Rule' })).toBeInTheDocument();
    // No "(Ungrouped)" suffix — wrapper is gone, so rule name renders verbatim.
    expect(screen.queryByText(/Ungrouped/)).not.toBeInTheDocument();
    // No ListGroup wrapper => no aria-expanded toggle on the treeitem.
    expect(treeItem).not.toHaveAttribute('aria-expanded');
    // Group interval surfaced inline since the group header isn't rendered for ungrouped rules.
    expect(within(treeItem).getByText(formatPrometheusDuration(ungroupedGroup.interval * 1000))).toBeInTheDocument();
  });

  it('should render an ungrouped recording rule directly', async () => {
    const recordingRule: GrafanaPromRecordingRuleDTO = {
      type: PromRuleType.Recording,
      name: 'My Recording Rule',
      query: 'count(up)',
      health: 'ok',
      uid: 'rec-rule-uid',
      folderUid: 'folder-123',
      isPaused: false,
    };
    const ungroupedGroup: GrafanaPromRuleGroupDTO = {
      name: `${NO_GROUP_PREFIX}rec-rule-uid`,
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [recordingRule],
    };

    render(<GrafanaRuleGroupListItem group={ungroupedGroup} namespaceName="TestFolder" />);

    const treeItem = await ui.treeItem.find();
    expect(within(treeItem).getByRole('link', { name: 'My Recording Rule' })).toBeInTheDocument();
    expect(treeItem).not.toHaveAttribute('aria-expanded');
    expect(within(treeItem).getByText(formatPrometheusDuration(ungroupedGroup.interval * 1000))).toBeInTheDocument();
  });

  it('should render the eval interval inline for a paused ungrouped rule', async () => {
    const pausedRule = mockGrafanaPromAlertingRule({ name: 'Paused Alert Rule', isPaused: true });
    const ungroupedGroup: GrafanaPromRuleGroupDTO = {
      name: `${NO_GROUP_PREFIX}paused-rule-uid`,
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [pausedRule],
    };

    render(<GrafanaRuleGroupListItem group={ungroupedGroup} namespaceName="TestFolder" />);

    const treeItem = await ui.treeItem.find();
    expect(within(treeItem).getByRole('link', { name: 'Paused Alert Rule' })).toBeInTheDocument();
    expect(within(treeItem).getByText(formatPrometheusDuration(ungroupedGroup.interval * 1000))).toBeInTheDocument();
  });

  it('should display normal group name for grouped rules', async () => {
    const grafanaRule = mockGrafanaPromAlertingRule({ name: 'My Alert Rule' });
    const groupedGroup: GrafanaPromRuleGroupDTO = {
      name: 'MyGroup',
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [grafanaRule],
    };

    render(<GrafanaRuleGroupListItem group={groupedGroup} namespaceName="TestFolder" />);

    expect(await ui.groupLink('MyGroup').find()).toBeInTheDocument();
    expect(screen.queryByText(/Ungrouped/)).not.toBeInTheDocument();
  });

  it('should render link to group details page with correct URL', async () => {
    const grafanaRule = mockGrafanaPromAlertingRule({ name: 'My Alert Rule' });
    const groupedGroup: GrafanaPromRuleGroupDTO = {
      name: 'MyGroup',
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [grafanaRule],
    };

    render(<GrafanaRuleGroupListItem group={groupedGroup} namespaceName="TestFolder" />);

    const link = await ui.groupLink('MyGroup').find();
    expect(link).toHaveAttribute(
      'href',
      expect.stringContaining('/alerting/grafana/namespaces/folder-123/groups/MyGroup/view')
    );
  });

  it('should render as treeitem with correct aria attributes', async () => {
    const grafanaRule = mockGrafanaPromAlertingRule({ name: 'My Alert Rule' });
    const group: GrafanaPromRuleGroupDTO = {
      name: 'TestGroup',
      file: 'TestFolder',
      folderUid: 'folder-123',
      interval: 60,
      rules: [grafanaRule],
    };

    render(<GrafanaRuleGroupListItem group={group} namespaceName="TestFolder" />);

    const treeItem = await ui.treeItem.find();
    expect(treeItem).toHaveAttribute('aria-expanded', 'false');
    expect(treeItem).toHaveAttribute('aria-selected', 'false');
  });
});
