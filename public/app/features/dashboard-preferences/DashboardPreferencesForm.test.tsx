import { act, render, screen, waitFor } from 'test/test-utils';

import { setBackendSrv } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setupMockServer } from '@grafana/test-utils/server';
import { mockDashboardPreferences, setMockDashboardPreferences, setTestFlags } from '@grafana/test-utils/unstable';
import { type DashboardPreferences, type DashboardPreferencesSpec } from 'app/api/clients/dashboard/v2beta1';
import { backendSrv } from 'app/core/services/backend_srv';

import { DashboardPreferencesForm, type DashboardPreferencesFormProps } from './DashboardPreferencesForm';
import { type Inherited } from './model';

setBackendSrv(backendSrv);
setupMockServer();

const TIER_NAME = 'folder-f1';

const storedTier = (spec: DashboardPreferencesSpec): DashboardPreferences => {
  setMockDashboardPreferences(TIER_NAME, spec);
  return {
    apiVersion: 'dashboard.grafana.app/v2beta1',
    kind: 'DashboardPreferences',
    metadata: { name: TIER_NAME, namespace: 'default' },
    spec,
  };
};

const inheritedTooltip: Inherited = {
  values: { cursorSync: 'Tooltip' },
  sources: { cursorSync: { tier: 'org', name: 'namespace' } },
};

const renderForm = (props: Partial<DashboardPreferencesFormProps> = {}) =>
  render(
    <DashboardPreferencesForm
      tierName={TIER_NAME}
      tierLabel="Team A"
      title="Dashboard preferences for Team A"
      intro="Intro"
      chain={['Grafana default', 'Main Org.', 'Team A']}
      inheritedLabel={(source) => (source.tier === 'org' ? 'Main Org.' : 'Parent')}
      readOnly={false}
      onSaved={() => {}}
      onConflict={async () => {}}
      {...props}
    />
  );

const save = async (user: ReturnType<typeof renderForm>['user']) => {
  await user.click(screen.getByRole('button', { name: 'Save preferences' }));
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument());
};

describe('DashboardPreferencesForm', () => {
  beforeEach(() => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
  });

  afterEach(async () => {
    await act(async () => {
      setTestFlags({});
    });
  });

  it('shows an inherited value with its source', () => {
    renderForm({ inherited: inheritedTooltip });

    expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
    expect(screen.getByText('Inherited from Main Org.')).toBeInTheDocument();
  });

  it('editing an inherited field sets it for this tier', async () => {
    const { user } = renderForm({ inherited: inheritedTooltip });

    await user.click(screen.getByRole('radio', { name: 'Crosshair' }));
    expect(screen.getByText('Set for Team A')).toBeInTheDocument();
    await save(user);

    expect(mockDashboardPreferences[TIER_NAME]).toEqual({ dashboard: { cursorSync: 'Crosshair' } });
  });

  it('reverting a set field goes back to the inherited value', async () => {
    const stored = storedTier({ dashboard: { cursorSync: 'Crosshair' } });
    const { user } = renderForm({ stored, inherited: inheritedTooltip });

    expect(screen.getByRole('radio', { name: 'Crosshair' })).toBeChecked();
    await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to Main Org.' }));

    expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
    expect(screen.getByText('Inherited from Main Org.')).toBeInTheDocument();
  });

  it('a reset field shows Grafana default, not the inherited value', async () => {
    const stored = storedTier({ reset: ['dashboard.cursorSync'] });
    const { user } = renderForm({ stored, inherited: inheritedTooltip });

    expect(screen.getByRole('radio', { name: 'Off' })).toBeChecked();
    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to Main Org.' }));
    expect(screen.getByRole('radio', { name: 'Tooltip' })).toBeChecked();
    expect(screen.getByText('1 unsaved change')).toBeInTheDocument();
    await save(user);

    expect(mockDashboardPreferences[TIER_NAME]).not.toHaveProperty('reset');
  });

  it('discard restores a cleared reset', async () => {
    const stored = storedTier({ reset: ['dashboard.cursorSync'] });
    const { user } = renderForm({ stored, inherited: inheritedTooltip });

    await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to Main Org.' }));
    await user.click(screen.getByRole('button', { name: 'Discard' }));

    expect(screen.getByRole('radio', { name: 'Off' })).toBeChecked();
    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save preferences' })).not.toBeInTheDocument();
  });

  it('offers the inherited refresh intervals', async () => {
    const { user } = renderForm({
      inherited: {
        values: { autoRefreshIntervals: ['1m', '7m'] },
        sources: { autoRefreshIntervals: { tier: 'org', name: 'namespace' } },
      },
    });

    await user.click(screen.getByLabelText(/^Auto refresh/));
    const options = screen.getAllByRole('option').map((option) => option.textContent);

    expect(options).toEqual(['Off', '1m', '7m']);
  });

  it('renders the chain', () => {
    renderForm();

    expect(screen.getByText('Grafana default › Main Org. › Team A')).toBeInTheDocument();
  });
});
