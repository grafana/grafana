import 'core-js/stable/structured-clone';
import { HttpResponse, http } from 'msw';
import { FormProvider, useForm } from 'react-hook-form';
import { type Props } from 'react-virtualized-auto-sizer';
import { render, screen, waitFor } from 'test/test-utils';

import { type TemplatesTestPayload, previewTemplateUrl } from 'app/features/alerting/unified/api/templateApi';
import { setupMswServer } from 'app/features/alerting/unified/mockApi';
import { grafanaAlertNotifiers } from 'app/features/alerting/unified/mockGrafanaNotifiers';
import { grantUserPermissions } from 'app/features/alerting/unified/mocks';
import {
  addTemplateToDb,
  resetTemplatesDb,
} from 'app/features/alerting/unified/mocks/server/handlers/k8s/templates.k8s';
import { AlertmanagerProvider } from 'app/features/alerting/unified/state/AlertmanagerContext';
import { type NotificationChannelOption, type NotifierDTO } from 'app/features/alerting/unified/types/alerting';
import { GRAFANA_RULES_SOURCE_NAME } from 'app/features/alerting/unified/utils/constants';
import { AccessControlAction } from 'app/types/accessControl';

import { ChannelSubForm } from './ChannelSubForm';
import { GrafanaCommonChannelSettings } from './GrafanaCommonChannelSettings';
import { type Notifier } from './notifiers';

jest.mock(
  'react-virtualized-auto-sizer',
  () =>
    ({ children }: Props) =>
      children({ width: 600, height: 400, scaledWidth: 1, scaledHeight: 1 })
);

const server = setupMswServer();

const templatedOption: NotificationChannelOption = {
  element: 'input',
  inputType: 'text',
  label: 'Message',
  description: '',
  placeholder: '{{ template "default.message" . }}',
  propertyName: 'message',
  required: false,
  secure: false,
  showWhen: { field: '', is: '' },
  validationRule: '',
  dependsOn: '',
};

const webhook: NotifierDTO = {
  ...grafanaAlertNotifiers.webhook,
  currentVersion: 'v1',
  versions: [
    { version: 'v0mimir1', label: 'Webhook (Legacy)', description: '', canCreate: false, options: [templatedOption] },
    {
      version: 'v0mimir2',
      label: 'Webhook (Legacy v2)',
      description: '',
      canCreate: false,
      options: [templatedOption],
    },
    { version: 'v1', label: 'Webhook', description: '', canCreate: true, options: [templatedOption] },
  ],
};
const slack: NotifierDTO = { ...grafanaAlertNotifiers.slack, options: [templatedOption], versions: undefined };
const notifiers: Notifier[] = [
  { dto: webhook, meta: { enabled: true, order: 1 } },
  { dto: slack, meta: { enabled: true, order: 2 } },
];

function Wrapper({ version }: { version?: string }) {
  const values = { __id: 'id-0', type: 'webhook', version, settings: { message: '' }, secureFields: {} };
  const form = useForm({ defaultValues: { name: 'cp', items: [values] } });
  return (
    <AlertmanagerProvider accessType="notification">
      <FormProvider {...form}>
        <ChannelSubForm
          defaultValues={values}
          initialValues={values}
          pathPrefix="items.0."
          integrationIndex={0}
          notifiers={notifiers}
          onDuplicate={jest.fn()}
          commonSettingsComponent={GrafanaCommonChannelSettings}
          isEditable
          isTestable={false}
          canModifyProtectedFields
          alertManagerSourceName={GRAFANA_RULES_SOURCE_NAME}
        />
      </FormProvider>
    </AlertmanagerProvider>
  );
}

type User = ReturnType<typeof render>['user'];

async function openPickerWith(user: User) {
  await user.click(await screen.findByText(/edit message/i));
  await user.click(await screen.findByRole('combobox', { name: 'Choose notification template' }));
}

async function openPicker(version?: string) {
  const { user } = render(<Wrapper version={version} />);
  await openPickerWith(user);
  return user;
}

function capturePreviewRequests() {
  const requests: TemplatesTestPayload[] = [];
  server.use(
    http.post(previewTemplateUrl, async ({ request }) => {
      requests.push((await request.json()) as TemplatesTestPayload);
      return HttpResponse.json({ results: [] });
    })
  );
  return requests;
}

describe('template picker follows the integration version (backend: Version != v1 => mimir kind)', () => {
  beforeEach(() => {
    grantUserPermissions([
      AccessControlAction.AlertingNotificationsRead,
      AccessControlAction.AlertingNotificationsExternalRead,
    ]);
    resetTemplatesDb();
    addTemplateToDb('legacy-group', '{{ define "legacy.msg" }} Legacy content {{ end }}', 'mimir');
  });

  it.each(['v0mimir1', 'v0mimir2'])('%s lists mimir-kind definitions', async (version) => {
    await openPicker(version);
    expect(screen.getByRole('option', { name: 'legacy.msg' })).toBeInTheDocument();
  });

  it('v1 lists grafana-kind definitions only', async () => {
    await openPicker('v1');
    expect(screen.getByRole('option', { name: 'slack-template' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'legacy.msg' })).not.toBeInTheDocument();
  });

  it('legacy does not list grafana-kind definitions', async () => {
    await openPicker('v0mimir1');
    expect(screen.getByRole('option', { name: 'legacy.msg' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'slack-template' })).not.toBeInTheDocument();
  });

  // the built-in defaults are grafana-kind, so a legacy integration can't render them
  it('legacy does not list the built-in Grafana default templates', async () => {
    await openPicker('v0mimir1');
    expect(screen.getByRole('option', { name: 'legacy.msg' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'default.message' })).not.toBeInTheDocument();
  });

  it.each([
    ['v0mimir1', 'Mimir variant'],
    ['v1', 'Grafana variant'],
  ])('%s resolves a name defined in both kinds to its own kind', async (version, expected) => {
    addTemplateToDb('shared-grafana', '{{ define "shared.name" }} Grafana variant {{ end }}', 'grafana');
    addTemplateToDb('shared-mimir', '{{ define "shared.name" }} Mimir variant {{ end }}', 'mimir');

    const user = await openPicker(version);
    await user.click(screen.getByRole('option', { name: 'shared.name' }));

    expect(await screen.findByRole('textbox', { name: 'Template content' })).toHaveTextContent(expected);
  });

  // backend: an empty version is normalised to v1
  it.each([undefined, ''])('version %p lists grafana-kind definitions', async (version) => {
    await openPicker(version);
    expect(screen.getByRole('option', { name: 'slack-template' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'legacy.msg' })).not.toBeInTheDocument();
  });

  // ChannelSubForm clears the version when the type changes, so the kind must follow the form value
  it('falls back to grafana-kind definitions when a legacy integration changes type', async () => {
    const { user } = render(<Wrapper version="v0mimir1" />);
    await user.click(await screen.findByRole('combobox', { name: 'Integration' }));
    await user.click(await screen.findByText('Slack'));

    await openPickerWith(user);

    expect(screen.getByRole('option', { name: 'slack-template' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'legacy.msg' })).not.toBeInTheDocument();
  });

  it('lists mimir-kind definitions again when switching back to the original legacy type', async () => {
    const { user } = render(<Wrapper version="v0mimir1" />);
    await user.click(await screen.findByRole('combobox', { name: 'Integration' }));
    await user.click(await screen.findByText('Slack'));
    await user.click(await screen.findByRole('combobox', { name: 'Integration' }));
    await user.click(await screen.findByRole('option', { name: /webhook/i }));

    await openPickerWith(user);

    expect(screen.getByRole('option', { name: 'legacy.msg' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: 'slack-template' })).not.toBeInTheDocument();
  });

  it('shows no templates for a legacy integration without mimir-kind groups, and the custom tab still works', async () => {
    resetTemplatesDb();
    const user = await openPicker('v0mimir1');

    expect(screen.queryAllByRole('option')).toHaveLength(0);

    await user.click(screen.getByRole('radio', { name: /enter custom message/i }));
    expect(await screen.findByRole('textbox', { name: /custom template value/i })).toBeInTheDocument();
  });

  // backend: the preview renders against the grafana kind unless told otherwise
  it.each([
    ['v0mimir1', 'mimir'],
    ['v1', 'grafana'],
  ])('%s previews the selected template with kind %s', async (version, expectedKind) => {
    const requests = capturePreviewRequests();
    const user = await openPicker(version);
    await user.click(screen.getByRole('option', { name: version === 'v1' ? 'slack-template' : 'legacy.msg' }));

    await waitFor(() => expect(requests.length).toBeGreaterThan(0));
    expect(requests.at(-1)?.kind ?? 'grafana').toBe(expectedKind);
  });
});
