import { render, screen } from 'test/test-utils';

import { Switch } from '@grafana/ui';

import { PreferenceRow, type PreferenceRowProps } from './PreferenceRow';

const setup = (props: Partial<PreferenceRowProps> = {}) => {
  const onRevert = jest.fn();
  const result = render(
    <PreferenceRow
      label="Preload panels"
      description="Load every panel when the dashboard opens."
      htmlFor="preload"
      source={{ kind: 'default' }}
      unsaved={false}
      readOnly={false}
      onRevert={onRevert}
      revertTargetLabel="Grafana default"
      {...props}
    >
      <Switch id="preload" />
    </PreferenceRow>
  );
  return { ...result, onRevert };
};

describe('PreferenceRow', () => {
  it('shows Grafana default without a revert button', () => {
    setup();

    expect(screen.getByText('Grafana default')).toBeInTheDocument();
    // Field renders the description inside the label.
    expect(screen.getByLabelText(/^Preload panels/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Revert Preload panels to Grafana default' })).not.toBeInTheDocument();
  });

  it('shows where a set value comes from and reverts it', async () => {
    const { user, onRevert } = setup({ source: { kind: 'set', tierLabel: 'Main Org.' } });

    expect(screen.getByText('Set for Main Org.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Revert Preload panels to Grafana default' }));
    expect(onRevert).toHaveBeenCalledTimes(1);
  });

  it('hides revert when read-only', () => {
    setup({ source: { kind: 'set', tierLabel: 'Main Org.' }, readOnly: true });

    expect(screen.getByText('Set for Main Org.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Revert Preload panels to Grafana default' })).not.toBeInTheDocument();
  });

  it('shows "Inherited from <tier>" and no revert for an inherited value', () => {
    setup({ source: { kind: 'inherited', fromLabel: 'Team A' } });

    expect(screen.getByText('Inherited from Team A')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Revert/ })).not.toBeInTheDocument();
  });

  it('shows "Grafana default (reset)" with a revert to the inherited value', async () => {
    const { user, onRevert } = setup({ source: { kind: 'reset' }, revertTargetLabel: 'Team A' });

    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Revert Preload panels to Team A' }));
    expect(onRevert).toHaveBeenCalledTimes(1);
  });

  it('a reset row has no revert when read-only', () => {
    setup({ source: { kind: 'reset' }, readOnly: true, revertTargetLabel: 'Team A' });

    expect(screen.getByText('Grafana default (reset)')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Revert/ })).not.toBeInTheDocument();
  });

  it('an unknown inherited value shows text instead of the control', () => {
    setup({ source: { kind: 'inherited-unknown', reason: 'unsaved' }, revertTargetLabel: 'the inherited value' });

    expect(screen.getByText('Inherited')).toBeInTheDocument();
    expect(screen.getByText('Inherited value, shown after you save')).toBeInTheDocument();
    expect(screen.queryByRole('switch')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Revert/ })).not.toBeInTheDocument();
    // The label doesn't point at the control that isn't rendered.
    expect(screen.getByText('Preload panels').closest('label')).not.toHaveAttribute('for', 'preload');
  });

  it('an inherited value that failed to load says so instead of promising it after a save', () => {
    setup({ source: { kind: 'inherited-unknown', reason: 'unavailable' }, revertTargetLabel: 'the inherited value' });

    expect(screen.getByText('Inherited')).toBeInTheDocument();
    expect(screen.getByText("Couldn't load the inherited value")).toBeInTheDocument();
    expect(screen.queryByText('Inherited value, shown after you save')).not.toBeInTheDocument();
    expect(screen.queryByRole('switch')).not.toBeInTheDocument();
  });

  it('marks an unsaved change', () => {
    setup({ unsaved: true });

    expect(screen.getByTitle('Unsaved change')).toBeInTheDocument();
  });

  it('shows no unsaved marker for a saved value', () => {
    setup();

    expect(screen.queryByTitle('Unsaved change')).not.toBeInTheDocument();
  });

  it('shows the error under the control', () => {
    setup({ error: 'below the minimum refresh interval' });

    expect(screen.getByText('below the minimum refresh interval')).toBeInTheDocument();
  });
});
