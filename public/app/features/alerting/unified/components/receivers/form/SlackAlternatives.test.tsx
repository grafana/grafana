import { render, screen } from 'test/test-utils';

import { usePluginBridge } from '../../../hooks/usePluginBridge';
import { SupportedPlugin } from '../../../types/pluginBridges';

import { SlackAlternatives } from './SlackAlternatives';

jest.mock('../../../hooks/usePluginBridge');
const mockUsePluginBridge = jest.mocked(usePluginBridge);

function withApps(installed: SupportedPlugin[]) {
  mockUsePluginBridge.mockImplementation((plugin) => ({
    loading: false,
    installed: installed.includes(plugin as SupportedPlugin),
  }));
}

describe('SlackAlternatives', () => {
  it('names the IRM app for Slack and the Assistant’s Slack app where the stack has both', () => {
    withApps([SupportedPlugin.Irm, SupportedPlugin.Assistant]);

    render(<SlackAlternatives />);

    expect(screen.getByRole('link', { name: 'IRM app for Slack' })).toHaveAttribute(
      'href',
      expect.stringContaining('/a/grafana-irm-app/integrations/apps/grate.irm.slack')
    );
    expect(screen.getByRole('link', { name: "Assistant's Slack app" })).toHaveAttribute(
      'href',
      expect.stringContaining('/a/grafana-assistant-app/settings/external-connections/slack')
    );
  });

  it('names only the app the stack has', () => {
    withApps([SupportedPlugin.Assistant]);

    render(<SlackAlternatives />);

    expect(screen.getByRole('link', { name: "Assistant's Slack app" })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'IRM app for Slack' })).not.toBeInTheDocument();
  });

  it('adds nothing where the stack has neither', () => {
    withApps([]);

    const { container } = render(<SlackAlternatives />);

    expect(container).toBeEmptyDOMElement();
  });
});
