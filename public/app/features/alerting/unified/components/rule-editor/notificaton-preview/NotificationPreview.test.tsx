import { HttpResponse, http } from 'msw';
import { render, screen, waitFor, within } from 'test/test-utils';
import { byRole, byTestId, byText } from 'testing-library-selector';

import {
  type AlertManagerDataSourceJsonData,
  AlertManagerImplementation,
  useAlertmanagerDataSources,
} from '@grafana/alerting/internal';
import { setAlertmanagerConfig } from 'app/features/alerting/unified/mocks/server/entities/alertmanagers';
import { AccessControlAction } from 'app/types/accessControl';

import { AlertmanagerChoice, MatcherOperator } from '../../../../../../plugins/datasource/alertmanager/types';
import { getMockConfig, setupMswServer } from '../../../mockApi';
import { grantUserPermissions, mockAlertQuery, mockAlertmanagerAlert, mockDataSource } from '../../../mocks';
import { mockPreviewApiResponse } from '../../../mocks/grafanaRulerApi';
import { setAlertmanagerChoices } from '../../../mocks/server/configure';
import { setupDataSources } from '../../../testSetup/datasources';
import { type Folder } from '../../../types/rule-form';
import { DataSourceType, GRAFANA_RULES_SOURCE_NAME } from '../../../utils/datasource';
import { NAMED_ROOT_LABEL_NAME } from '../../notification-policies/useNotificationPolicyRoute';

import { NotificationPreview } from './NotificationPreview';

jest.mock('../../../useRouteGroupsMatcher');

jest.mock('@grafana/alerting/internal', () =>
  jest.requireActual('test/helpers/partialMock').partialMock(jest.requireActual('@grafana/alerting/internal'), {
    useAlertmanagerDataSources: jest.fn(),
  })
);

jest.mock('../../../utils/datasource', () =>
  jest.requireActual('test/helpers/partialMock').partialMock(jest.requireActual('../../../utils/datasource'), {
    getDatasourceAPIUid: jest.fn((ds: string) => ds),
  })
);

const ui = {
  contactPointGroup: byRole('list'),
  grafanaAlertManagerLabel: byText(/alertmanager:grafana/i),
  externalAlertmanagersError: byRole('alert', { name: /could not load the external alertmanagers/i }),
  skeleton: byTestId('notification-preview-skeleton'),
  otherAlertManagerLabel: byText(/alertmanager:other_am/i),
  expandButton: byRole('button', { name: 'Expand policy route' }),
  seeDetails: byRole('button', { name: 'View route' }),
  details: {
    drawer: byRole('dialog'),
    linkToPolicyTree: byRole('link', { name: /view notification policy tree/i }),
  },
};

const server = setupMswServer();

beforeEach(() => {
  jest.clearAllMocks();
  jest
    .mocked(useAlertmanagerDataSources)
    .mockImplementation(jest.requireActual('@grafana/alerting/internal').useAlertmanagerDataSources);
  setupDataSources();
});

const alertQuery = mockAlertQuery({ datasourceUid: 'whatever', refId: 'A' });

const mockConfig = getMockConfig((amConfigBuilder) =>
  amConfigBuilder
    .withRoute((routeBuilder) =>
      routeBuilder
        .withReceiver('email')
        .addRoute((rb) => rb.withReceiver('slack').addMatcher('tomato', MatcherOperator.equal, 'red'))
        .addRoute((rb) => rb.withReceiver('opsgenie').addMatcher('team', MatcherOperator.equal, 'operations'))
    )
    .addReceivers((b) => b.withName('email').addEmailConfig((eb) => eb.withTo('test@example.com')))
    .addReceivers((b) => b.withName('slack'))
    .addReceivers((b) => b.withName('opsgenie'))
);

const otherAlertmanager = mockDataSource<AlertManagerDataSourceJsonData>({
  uid: 'other-am',
  name: 'OTHER_AM',
  type: DataSourceType.Alertmanager,
  jsonData: { implementation: AlertManagerImplementation.mimir, handleGrafanaManagedAlerts: true },
});

function mockOneAlertManager() {
  setAlertmanagerChoices(AlertmanagerChoice.Internal, 0);
  setAlertmanagerConfig(GRAFANA_RULES_SOURCE_NAME, mockConfig);
}

function mockTwoAlertManagers() {
  setupDataSources(otherAlertmanager);
  setAlertmanagerChoices(AlertmanagerChoice.All, 1);

  setAlertmanagerConfig(GRAFANA_RULES_SOURCE_NAME, mockConfig);
  setAlertmanagerConfig('OTHER_AM', mockConfig);
}

function mockHasEditPermission(enabled: boolean) {
  const onlyReadPermissions = [
    AccessControlAction.AlertingNotificationsRead,
    AccessControlAction.AlertingNotificationsExternalRead,
  ];

  const readAndWritePermissions = [
    AccessControlAction.AlertingNotificationsRead,
    AccessControlAction.AlertingNotificationsWrite,
    AccessControlAction.AlertingNotificationsExternalRead,
    AccessControlAction.AlertingNotificationsExternalWrite,
  ];

  return enabled ? grantUserPermissions(readAndWritePermissions) : grantUserPermissions(onlyReadPermissions);
}

const folder: Folder = {
  uid: '1',
  title: 'title',
};

describe('NotificationPreview', () => {
  it('should render notification preview without alert manager label, when having only one alert manager configured to receive alerts', async () => {
    mockHasEditPermission(false); // Grant read permissions
    mockOneAlertManager();
    mockPreviewApiResponse(server, [
      mockAlertmanagerAlert({
        labels: { tomato: 'red', avocate: 'green' },
      }),
    ]);

    render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

    // wait for loading to finish
    await waitFor(async () => {
      const matchingContactPoint = await ui.contactPointGroup.findAll();
      expect(matchingContactPoint).toHaveLength(1);
    });

    // we expect the alert manager label to be missing as there is only one alert manager configured to receive alerts
    expect(ui.grafanaAlertManagerLabel.query()).not.toBeInTheDocument();
    expect(ui.otherAlertManagerLabel.query()).not.toBeInTheDocument();

    const matchingContactPoint = await ui.contactPointGroup.findAll();
    expect(matchingContactPoint[0]).toHaveTextContent(/Delivered to slack/);
    expect(matchingContactPoint[0]).toHaveTextContent(/1 instance/);
  });

  it('should render notification preview with alert manager sections, when having more than one alert manager configured to receive alerts', async () => {
    mockHasEditPermission(false); // Grant read permissions
    // two alert managers configured  to receive alerts
    mockTwoAlertManagers();
    mockPreviewApiResponse(server, [
      mockAlertmanagerAlert({
        labels: { tomato: 'red', avocate: 'green' },
      }),
    ]);

    render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

    // wait for loading to finish
    await waitFor(async () => {
      const matchingContactPoint = await ui.contactPointGroup.findAll();
      expect(matchingContactPoint).toHaveLength(2);
    });

    // we expect the alert manager label to be present as there is more than one alert manager configured to receive alerts
    expect(await ui.grafanaAlertManagerLabel.find()).toBeInTheDocument();
    expect(await ui.otherAlertManagerLabel.find()).toBeInTheDocument();

    const matchingContactPoint = await ui.contactPointGroup.findAll();

    expect(matchingContactPoint).toHaveLength(2);
    expect(matchingContactPoint[0]).toHaveTextContent(/Delivered to slack/);
    expect(matchingContactPoint[0]).toHaveTextContent(/1 instance/);

    expect(matchingContactPoint[1]).toHaveTextContent(/Delivered to slack/);
    expect(matchingContactPoint[1]).toHaveTextContent(/1 instance/);
  });

  it('should show routing preview when user has only managed routes read permission', async () => {
    grantUserPermissions([AccessControlAction.ActionAlertingManagedRoutesRead]);
    mockOneAlertManager();
    mockPreviewApiResponse(server, [
      mockAlertmanagerAlert({
        labels: { tomato: 'red', avocate: 'green' },
      }),
    ]);

    render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

    await waitFor(async () => {
      const matchingContactPoint = await ui.contactPointGroup.findAll();
      expect(matchingContactPoint).toHaveLength(1);
    });

    expect(screen.queryByRole('alert', { name: /preview not available/i })).not.toBeInTheDocument();
  });

  it('should show permission warning when user cannot view notification policies', async () => {
    grantUserPermissions([AccessControlAction.AlertingReceiversRead]);
    mockOneAlertManager();
    mockPreviewApiResponse(server, [
      mockAlertmanagerAlert({
        labels: { tomato: 'red', avocate: 'green' },
      }),
    ]);

    render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

    await waitFor(() => {
      expect(screen.getByRole('alert', { name: /preview not available/i })).toBeInTheDocument();
    });

    expect(ui.contactPointGroup.query()).not.toBeInTheDocument();
  });

  it('should show an error when the notification policies cannot be loaded', async () => {
    mockHasEditPermission(false);
    mockOneAlertManager();
    mockPreviewApiResponse(server, [mockAlertmanagerAlert({ labels: { tomato: 'red' } })]);
    server.use(
      http.get('/apis/notifications.alerting.grafana.app/v1beta1/namespaces/:namespace/routingtrees', () =>
        HttpResponse.json({ message: 'boom' }, { status: 500 })
      )
    );

    render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

    expect(await screen.findByText(/could not load routing preview for grafana/i)).toBeInTheDocument();
    expect(screen.getByText(/boom/)).toBeInTheDocument();
  });

  it('should show an error instead of a blank preview when the selected policy no longer exists', async () => {
    mockHasEditPermission(false);
    mockOneAlertManager();
    mockPreviewApiResponse(server, [mockAlertmanagerAlert({ labels: { tomato: 'red' } })]);

    render(
      <NotificationPreview
        alertQueries={[alertQuery]}
        customLabels={[]}
        condition="A"
        folder={folder}
        policyName="deleted-policy"
      />
    );

    expect(await screen.findByText(/could not load routing preview for grafana/i)).toBeInTheDocument();
    expect(screen.getByText(/deleted-policy/)).toBeInTheDocument();
  });

  // Regression test for bug #3 from PR #124697:
  // __grafana_managed_route__ is routing infrastructure and must never be shown to users —
  // neither in the instance label list nor in the "Non-matching labels" section of the route drawer.
  it('should not display __grafana_managed_route__ label in the notification preview', async () => {
    mockHasEditPermission(true);
    mockOneAlertManager();
    mockPreviewApiResponse(server, [
      mockAlertmanagerAlert({
        labels: { tomato: 'red', [NAMED_ROOT_LABEL_NAME]: 'my-policy' },
      }),
    ]);

    const { user } = render(
      <NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />
    );

    await waitFor(async () => {
      const matchingContactPoint = await ui.contactPointGroup.findAll();
      expect(matchingContactPoint).toHaveLength(1);
    });

    // Expand instance list
    await user.click(await ui.expandButton.find());

    // The internal routing label must not be visible anywhere on the page
    expect(screen.queryByText(NAMED_ROOT_LABEL_NAME)).not.toBeInTheDocument();
    expect(screen.queryByText('my-policy')).not.toBeInTheDocument();

    // Open the route drawer and verify the label is absent from "Non-matching labels" too
    await user.click(await ui.seeDetails.find());
    const drawer = ui.details.drawer.getAll()[0];
    expect(within(drawer).queryByText(NAMED_ROOT_LABEL_NAME)).not.toBeInTheDocument();
  });

  it('should render details when clicking see details button', async () => {
    mockHasEditPermission(true);
    mockOneAlertManager();
    mockPreviewApiResponse(server, [
      mockAlertmanagerAlert({
        labels: { tomato: 'red', avocate: 'green' },
      }),
    ]);

    const { user } = render(
      <NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />
    );
    // wait for loading to finish
    await waitFor(async () => {
      const matchingContactPoint = await ui.contactPointGroup.findAll();
      expect(matchingContactPoint).toHaveLength(1);
    });

    // expand the matching contact point to show instances
    await user.click(await ui.expandButton.find());

    // click "view route"
    await user.click(await ui.seeDetails.find());

    // grab drawer and assert within
    const drawer = ui.details.drawer.getAll()[0];
    expect(drawer).toBeInTheDocument();

    // assert within the drawer
    expect(within(drawer).getByRole('heading', { name: 'Default policy' })).toBeInTheDocument();
    expect(within(drawer).getByText(/non-matching labels/i)).toBeInTheDocument();
    expect(ui.details.linkToPolicyTree.get()).toBeInTheDocument();
  });

  describe('when the Alertmanager data source list', () => {
    beforeEach(() => {
      mockHasEditPermission(false);
      mockPreviewApiResponse(server, [mockAlertmanagerAlert({ labels: { tomato: 'red' } })]);
    });

    it('is loading, shows a skeleton instead of the Alertmanagers', async () => {
      mockTwoAlertManagers();
      jest.mocked(useAlertmanagerDataSources).mockReturnValue({ items: [], isLoading: true });

      render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

      expect(await ui.skeleton.find()).toBeInTheDocument();
      expect(ui.contactPointGroup.query()).not.toBeInTheDocument();
    });

    it('fails, shows the Grafana Alertmanager and a warning', async () => {
      mockTwoAlertManagers();
      jest
        .mocked(useAlertmanagerDataSources)
        .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

      render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

      expect(await ui.externalAlertmanagersError.find()).toBeInTheDocument();
      await waitFor(async () => {
        expect(await ui.contactPointGroup.findAll()).toHaveLength(1);
      });
      expect(ui.otherAlertManagerLabel.query()).not.toBeInTheDocument();
    });

    it('fails while Grafana sends alerts only to external Alertmanagers, shows the warning and no preview', async () => {
      mockTwoAlertManagers();
      setAlertmanagerChoices(AlertmanagerChoice.External, 1);
      jest
        .mocked(useAlertmanagerDataSources)
        .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

      render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

      expect(await ui.externalAlertmanagersError.find()).toBeInTheDocument();
      expect(ui.contactPointGroup.query()).not.toBeInTheDocument();
    });

    it('fails while Grafana sends alerts only to the built-in Alertmanager, shows no warning', async () => {
      mockOneAlertManager();
      jest
        .mocked(useAlertmanagerDataSources)
        .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

      render(<NotificationPreview alertQueries={[alertQuery]} customLabels={[]} condition="A" folder={folder} />);

      await waitFor(async () => {
        expect(await ui.contactPointGroup.findAll()).toHaveLength(1);
      });
      expect(ui.externalAlertmanagersError.query()).not.toBeInTheDocument();
    });
  });
});
