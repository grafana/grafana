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

  it('reverting a value set over a reset goes back to the reset', async () => {
    const stored = storedTier({ reset: ['dashboard.cursorSync'] });
    const { user } = renderForm({ stored, inherited: inheritedTooltip });

    await user.click(screen.getByRole('radio', { name: 'Crosshair' }));
    await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to Grafana default' }));

    expect(screen.getByRole('radio', { name: 'Off' })).toBeChecked();
    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();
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

  describe('when inherited values were read for the tier itself', () => {
    // From `merged` on the folder itself, so the tier's own cursor sync hides what's under it.
    const inheritedFromSelf: Inherited = {
      values: { cursorSync: 'Crosshair', preload: true },
      sources: { cursorSync: { tier: 'folder', name: TIER_NAME }, preload: { tier: 'folder' } },
    };
    const renderSetFields = () =>
      renderForm({
        stored: storedTier({ dashboard: { cursorSync: 'Crosshair' } }),
        inherited: inheritedFromSelf,
        inheritedUnknown: 'set-fields',
        inheritedLabel: (source) => (source.tier === 'org' ? 'Main Org.' : 'a parent folder'),
      });

    it('shows a field the tier does not set as inherited', () => {
      renderSetFields();

      expect(screen.getByText('Inherited from a parent folder')).toBeInTheDocument();
      expect(screen.getByLabelText(/^Preload panels/)).toBeChecked();
    });

    it('reverting a field the tier sets shows that its inherited value is unknown', async () => {
      const { user } = renderSetFields();

      await user.click(screen.getByRole('button', { name: 'Revert Cursor sync to the inherited value' }));

      expect(screen.getByText('Inherited')).toBeInTheDocument();
      expect(screen.getByText('Inherited value, shown after you save')).toBeInTheDocument();
      expect(screen.queryByRole('radio', { name: 'Crosshair' })).not.toBeInTheDocument();
    });
  });

  it('with no inherited values, shows unknown values rather than Grafana defaults', () => {
    renderForm({
      stored: storedTier({ dashboard: { preload: true }, reset: ['dashboard.cursorSync'] }),
      inheritedUnknown: 'all',
    });

    expect(screen.getByText('Set for Team A')).toBeInTheDocument();
    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();
    expect(screen.getAllByText('Inherited')).toHaveLength(3);
    expect(screen.getAllByText("Couldn't load the inherited value")).toHaveLength(3);
    // Saving doesn't load them, and a read-only viewer can't save.
    expect(screen.queryByText('Inherited value, shown after you save')).not.toBeInTheDocument();
    expect(screen.queryByText('Grafana default')).not.toBeInTheDocument();
  });

  it('renders the chain', () => {
    renderForm();

    expect(screen.getByText('Grafana default › Main Org. › Team A')).toBeInTheDocument();
  });
});
