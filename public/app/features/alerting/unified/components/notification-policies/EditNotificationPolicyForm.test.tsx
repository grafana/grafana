import { noop } from 'lodash';
import { render, screen } from 'test/test-utils';
import { byLabelText, byRole } from 'testing-library-selector';

import { selectors } from '@grafana/e2e-selectors';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { Button } from '@grafana/ui';
import { setupMswServer } from 'app/features/alerting/unified/mockApi';
import { grantUserPermissions } from 'app/features/alerting/unified/mocks';
import { GRAFANA_RULES_SOURCE_NAME } from 'app/features/alerting/unified/utils/constants';
import { AccessControlAction } from 'app/types/accessControl';

import { MatcherOperator, type RouteWithID } from '../../../../../plugins/datasource/alertmanager/types';
import { AlertmanagerProvider } from '../../state/AlertmanagerContext';
import { type FormAmRoute } from '../../types/amroutes';

import { AmRoutesExpandedForm } from './EditNotificationPolicyForm';

const ui = {
  error: byRole('alert'),
  overrideTimingsSwitch: byLabelText(/Override general timings/),
  submitBtn: byRole('button', { name: /Update default policy/ }),
  groupWaitInput: byRole('textbox', { name: /Group wait/ }),
  groupIntervalInput: byRole('textbox', { name: /Group interval/ }),
  repeatIntervalInput: byRole('textbox', { name: /Repeat interval/ }),
};

setupMswServer();

// TODO Default and Notification policy form should be unified so we don't need to maintain two almost identical forms
describe('EditNotificationPolicyForm', function () {
  beforeEach(() => {
    grantUserPermissions([
      AccessControlAction.AlertingNotificationsRead,
      AccessControlAction.AlertingNotificationsWrite,
    ]);
  });
  describe('Timing options', function () {
    it('should render prometheus duration strings in form inputs', async function () {
      renderRouteForm({
        id: '1',
        group_wait: '1m30s',
        group_interval: '2d4h30m35s',
        repeat_interval: '1w2d6h',
      });

      expect(ui.overrideTimingsSwitch.get()).toBeChecked();
      expect(ui.groupWaitInput.get()).toHaveValue('1m30s');
      expect(ui.groupIntervalInput.get()).toHaveValue('2d4h30m35s');
      expect(ui.repeatIntervalInput.get()).toHaveValue('1w2d6h');
    });

    it('should allow submitting valid prometheus duration strings', async function () {
      const onSubmit = jest.fn();
      const { user } = renderRouteForm(
        {
          id: '1',
          receiver: 'default',
        },
        onSubmit
      );

      await user.click(ui.overrideTimingsSwitch.get());

      await user.type(ui.groupWaitInput.get(), '5m25s');
      await user.type(ui.groupIntervalInput.get(), '35m40s');
      await user.type(ui.repeatIntervalInput.get(), '4h30m');

      await user.click(ui.submitBtn.get());

      expect(ui.error.queryAll()).toHaveLength(0);
      expect(onSubmit).toHaveBeenCalledWith(
        expect.objectContaining<Partial<FormAmRoute>>({
          groupWaitValue: '5m25s',
          groupIntervalValue: '35m40s',
          repeatIntervalValue: '4h30m',
        }),
        expect.anything()
      );
    });
  });

  it('should show an error if repeat interval is lower than group interval', async function () {
    const onSubmit = jest.fn();
    const { user } = renderRouteForm(
      {
        id: '1',
        receiver: 'default',
      },
      onSubmit
    );

    await user.click(ui.overrideTimingsSwitch.get());

    await user.type(ui.groupWaitInput.get(), '5m25s');
    await user.type(ui.groupIntervalInput.get(), '35m40s');
    await user.type(ui.repeatIntervalInput.get(), '30m');

    await user.click(ui.submitBtn.get());

    expect(ui.error.getAll()).toHaveLength(1);
    expect(ui.error.get()).toHaveTextContent('Repeat interval should be higher or equal to Group interval');
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it('should allow resetting existing timing options', async function () {
    const onSubmit = jest.fn();
    const { user } = renderRouteForm(
      {
        id: '0',
        receiver: 'default',
        group_wait: '1m30s',
        group_interval: '2d4h30m35s',
        repeat_interval: '1w2d6h',
      },
      onSubmit
    );

    await user.clear(ui.groupWaitInput.get());
    await user.clear(ui.groupIntervalInput.get());
    await user.clear(ui.repeatIntervalInput.get());

    await user.click(ui.submitBtn.get());

    expect(ui.error.queryAll()).toHaveLength(0);
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining<Partial<FormAmRoute>>({
        groupWaitValue: '',
        groupIntervalValue: '',
        repeatIntervalValue: '',
      }),
      expect.anything()
    );
  });
});

describe('EditNotificationPolicyForm with Label management', () => {
  beforeAll(() => {
    // The picker's option list is virtualized and needs a size to render options in JSDOM.
    mockBoundingClientRect({ width: 200, height: 400 });
  });

  beforeEach(() => {
    grantUserPermissions([
      AccessControlAction.AlertingNotificationsRead,
      AccessControlAction.AlertingNotificationsWrite,
    ]);
  });

  it('picks labels and values from Label management, and keeps one it does not list', async () => {
    const onSubmit = jest.fn();
    const { user } = renderRouteForm(
      { id: '1', receiver: 'default', object_matchers: [['team', MatcherOperator.equal, 'frontend']] },
      onSubmit
    );

    await user.click(screen.getByRole('combobox', { name: /^label$/i }));
    expect(await screen.findByRole('option', { name: /^stage/ })).toHaveTextContent('From Label management');
    await user.keyboard('{Escape}');

    await user.click(screen.getByRole('combobox', { name: /^value$/i }));
    await user.click(await screen.findByRole('option', { name: /^platform/ }));

    await user.click(screen.getByRole('button', { name: /add matcher/i }));
    await user.type(screen.getAllByRole('combobox', { name: /^label$/i })[1], 'cluster');
    await user.type(screen.getAllByRole('combobox', { name: /^value$/i })[1], 'eu-west');
    await user.click(ui.submitBtn.get());

    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining<Partial<FormAmRoute>>({
        object_matchers: [
          { name: 'team', operator: MatcherOperator.equal, value: 'platform' },
          { name: 'cluster', operator: MatcherOperator.equal, value: 'eu-west' },
        ],
      }),
      expect.anything()
    );
  });

  it('offers the labels Label management curates to group by', async () => {
    const onSubmit = jest.fn();
    const { user } = renderRouteForm({ id: '1', receiver: 'default' }, onSubmit);

    await user.click(screen.getByLabelText(/override grouping/i));
    await user.click(screen.getByRole('combobox', { name: 'Group by' }));
    const stage = (await screen.findAllByTestId(selectors.components.Select.option)).find((option) =>
      option.textContent?.startsWith('stage')
    );
    if (!stage) {
      throw new Error('Group by does not offer stage');
    }
    expect(stage).toHaveTextContent('From Label management');
    await user.click(stage);
    await user.click(ui.submitBtn.get());

    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining<Partial<FormAmRoute>>({ groupBy: expect.arrayContaining(['stage']) }),
      expect.anything()
    );
  });
});

function renderRouteForm(route: RouteWithID, onSubmit: (route: Partial<FormAmRoute>) => void = noop) {
  return render(
    <AlertmanagerProvider accessType="instance" alertmanagerSourceName={GRAFANA_RULES_SOURCE_NAME}>
      <AmRoutesExpandedForm
        actionButtons={<Button type="submit">Update default policy</Button>}
        onSubmit={onSubmit}
        route={route}
      />
    </AlertmanagerProvider>
  );
}
