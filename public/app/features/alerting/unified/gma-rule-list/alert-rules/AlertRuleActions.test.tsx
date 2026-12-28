import { HttpResponse, http } from 'msw';
import { type Props as AutoSizerProps } from 'react-virtualized-auto-sizer';
import { render, screen, userEvent } from 'test/test-utils';

import { API_GROUP, API_VERSION, type AlertRule } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { useAssistant } from '@grafana/assistant';
import { type GrafanaConfig, type PluginExtensionLink, PluginExtensionTypes, locationUtil } from '@grafana/data';
import { setPluginLinksHook } from '@grafana/runtime';
import { AnnoKeyFolder } from 'app/features/apiserver/types';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../../mockApi';
import { setFolderResponse, setRulesAPIGroupVersions } from '../../mocks/server/configure';
import { getAlertRuleHandlerV1Beta1 } from '../../mocks/server/handlers/k8s/alertRules.k8s';
import { grantPermissionsHelper } from '../../test/test-utils';
import { getAlertRuleHandler, mockK8sAlertRule } from '../mocks/handlers';

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn(),
}));

// Monaco is painful in jsdom; the export drawer uses AutoSizer which needs a measured container.
jest.mock('@grafana/ui', () => ({
  ...jest.requireActual('@grafana/ui'),
  CodeEditor: ({ value }: { value: string }) => <textarea data-testid="code-editor" value={value} readOnly />,
}));
jest.mock(
  'react-virtualized-auto-sizer',
  () =>
    ({ children }: AutoSizerProps) =>
      children({ height: 600, width: 800, scaledHeight: 600, scaledWidth: 800 })
);
const mockUseAssistant = jest.mocked(useAssistant);

function pluginLink(pluginId: string, title: string): PluginExtensionLink {
  return { id: title, pluginId, title, description: title, type: PluginExtensionTypes.link, onClick: jest.fn() };
}

setPluginLinksHook(() => ({
  links: [
    pluginLink('grafana-slo-app', 'Edit this SLO'),
    { ...pluginLink('grafana-slo-app', 'SLO Dashboard'), onClick: undefined, path: '/d/slo', openInNewTab: true },
    pluginLink('other-app', 'Other plugin action'),
  ],
  isLoading: false,
}));

function setAppSubUrl(appSubUrl: string) {
  locationUtil.initialize({
    config: { appSubUrl } as GrafanaConfig,
    getVariablesUrlParams: jest.fn(),
    getTimeRangeForUrl: jest.fn(),
  });
}

function setAssistantAvailable(isAvailable: boolean) {
  mockUseAssistant.mockReturnValue({
    isLoading: false,
    isAvailable,
    openAssistant: isAvailable ? jest.fn() : undefined,
    closeAssistant: jest.fn(),
    toggleAssistant: jest.fn(),
  });
}

import { AlertRuleActions } from './AlertRuleActions';
const server = setupMswServer();

const RULE_FOLDER_UID = 'rule-folder';

const canRead = { [AccessControlAction.AlertingRuleRead]: true, [AccessControlAction.FoldersRead]: true };
const canWrite = { [AccessControlAction.AlertingRuleUpdate]: true };
const canDelete = { [AccessControlAction.AlertingRuleDelete]: true };

function setRuleFolderAccess(accessControl: Record<string, boolean>) {
  setFolderResponse({ uid: RULE_FOLDER_UID, accessControl: { ...canRead, ...accessControl } });
}

function ruleWithPerms({
  paused = false,
}: {
  paused?: boolean;
} = {}): AlertRule {
  setRuleFolderAccess({ ...canWrite, ...canDelete });
  return {
    ...mockK8sAlertRule({ uid: 'rule-1', title: 'CPU high' }),
    metadata: {
      name: 'rule-1',
      annotations: {
        [AnnoKeyFolder]: RULE_FOLDER_UID,
      },
    },
    spec: {
      title: 'CPU high',
      expressions: {},
      execErrState: 'Error',
      noDataState: 'NoData',
      trigger: { interval: '1m' },
      paused,
    },
  };
}

function renderActions(rule: AlertRule) {
  return render(
    <ul>
      <li>
        <AlertRuleActions rule={rule} />
      </li>
    </ul>
  );
}

describe('AlertRuleActions', () => {
  beforeEach(() => {
    grantPermissionsHelper([AccessControlAction.AlertingRuleCreate]);
    setAssistantAvailable(false);
  });

  afterEach(() => {
    jest.restoreAllMocks();
    setAppSubUrl('');
  });

  it('shows Edit, Pause and Duplicate with write access to the rule folder and the create permission', async () => {
    const rule = ruleWithPerms();
    setRuleFolderAccess(canWrite);
    renderActions(rule);

    expect(await screen.findByRole('link', { name: 'Edit' })).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: /Pause/i })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: /Duplicate/i })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: /Delete/i })).not.toBeInTheDocument();
  });

  it('shows Delete, Silence, View and Copy link with delete and silence access to the rule folder', async () => {
    grantPermissionsHelper([]);
    const rule = ruleWithPerms();
    setRuleFolderAccess({ ...canDelete, [AccessControlAction.AlertingSilenceCreate]: true });
    renderActions(rule);

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: /Silence notifications/i })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: /Delete/i })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: /View/i })).toBeInTheDocument();
    expect(screen.getByRole('menuitem', { name: /Copy link/i })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Edit' })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: /Pause/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: /Duplicate/i })).not.toBeInTheDocument();
  });

  it('shows Resume when rule is paused', async () => {
    renderActions(ruleWithPerms({ paused: true }));

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: /Resume/i })).toBeInTheDocument();
  });

  it('shows Delete confirmation dialog on Delete click', async () => {
    renderActions(ruleWithPerms());

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Delete/i }));
    expect(await screen.findByRole('dialog')).toHaveTextContent('Delete "CPU high"?');
  });

  it('shows Analyze in More menu only when the assistant is available', async () => {
    setAssistantAvailable(true);
    renderActions(ruleWithPerms());

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: /Analyze rule/i })).toBeInTheDocument();
  });

  it('hides Analyze when the assistant is not available', async () => {
    renderActions(ruleWithPerms());

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await screen.findByRole('menuitem', { name: /View/i });
    expect(screen.queryByRole('menuitem', { name: /Analyze rule/i })).not.toBeInTheDocument();
  });

  it('calls DELETE to delete the rule after confirmation', async () => {
    let deleteCalled = false;
    server.use(
      http.delete(`/apis/${API_GROUP}/${API_VERSION}/namespaces/:namespace/alertrules/:name`, () => {
        deleteCalled = true;
        return HttpResponse.json({}, { status: 200 });
      })
    );

    renderActions(ruleWithPerms());
    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Delete/i }));
    await userEvent.click(await screen.findByRole('button', { name: /Delete/i }));

    expect(deleteCalled).toBe(true);
  });

  it('opens the Export drawer with a sanitized YAML manifest when the Export menu item is clicked', async () => {
    const rule = ruleWithPerms();
    server.use(getAlertRuleHandlerV1Beta1([rule]));
    renderActions(rule);
    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Export/i }));

    expect(await screen.findByRole('dialog', { name: /Export/i })).toBeInTheDocument();
    const editor = (await screen.findByTestId('code-editor')) as HTMLTextAreaElement;
    // Shows the sanitized manifest: keeps apiVersion, kind, metadata.name, spec; drops server-populated fields.
    expect(editor.value).toContain('apiVersion: rules.alerting.grafana.app/v1beta1');
    expect(editor.value).toContain('kind: AlertRule');
    expect(editor.value).toContain('name: rule-1');
    expect(editor.value).not.toContain('resourceVersion');
    expect(editor.value).not.toContain('namespace:');
  });

  // The frontend can run against a backend that only serves v0alpha1; export should still work
  // against the served version rather than always hitting v1beta1 and failing.
  it('falls back to the v0alpha1 GET when the backend only serves v0alpha1', async () => {
    setRulesAPIGroupVersions(['v0alpha1']);
    const rule = ruleWithPerms();
    server.use(getAlertRuleHandler([rule]));
    renderActions(rule);
    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Export/i }));

    const editor = (await screen.findByTestId('code-editor')) as HTMLTextAreaElement;
    expect(editor.value).toContain('apiVersion: rules.alerting.grafana.app/v0alpha1');
    expect(editor.value).toContain('kind: AlertRule');
    expect(editor.value).toContain('name: rule-1');
  });

  it('does not show the legacy File Provisioning banner in the Export drawer', async () => {
    const rule = ruleWithPerms();
    server.use(getAlertRuleHandlerV1Beta1([rule]));
    renderActions(rule);
    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Export/i }));
    await screen.findByTestId('code-editor');

    // The k8s manifest is not a File-Provisioning payload; the inherited banner would mislead users.
    expect(screen.queryByText(/File Provisioning/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/File-provisioning format/i)).not.toBeInTheDocument();
  });

  it('shows and opens the Silence drawer when user has AlertingInstanceCreate permission', async () => {
    grantPermissionsHelper([AccessControlAction.AlertingInstanceCreate]);
    renderActions(ruleWithPerms());

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Silence notifications/i }));

    expect(await screen.findByRole('dialog')).toBeInTheDocument();
  });

  it("shows only the actions of the plugin that created the rule, not other plugins' actions", async () => {
    const rule = ruleWithPerms();
    rule.spec.labels = { __grafana_origin: 'plugin/grafana-slo-app' };
    renderActions(rule);

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: 'Edit this SLO' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Other plugin action' })).not.toBeInTheDocument();
  });

  it.each(['', '/grafana'])(
    'links a plugin action that only has a path to that path under app subpath "%s", in a new tab',
    async (appSubUrl) => {
      setAppSubUrl(appSubUrl);
      const rule = ruleWithPerms();
      rule.spec.labels = { __grafana_origin: 'plugin/grafana-slo-app' };
      renderActions(rule);

      await userEvent.click(screen.getByRole('button', { name: 'More' }));
      const dashboardLink = await screen.findByRole('menuitem', { name: 'SLO Dashboard' });
      expect(dashboardLink).toHaveAttribute('href', `${appSubUrl}/d/slo`);
      expect(dashboardLink).toHaveAttribute('target', '_blank');
    }
  );

  it('shows no plugin actions for a rule no plugin created', async () => {
    renderActions(ruleWithPerms());

    await userEvent.click(screen.getByRole('button', { name: 'More' }));
    expect(await screen.findByRole('menuitem', { name: /Copy link/i })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Edit this SLO' })).not.toBeInTheDocument();
  });
});
