import { render, screen } from 'test/test-utils';

import { PluginDocsTab } from './PluginDocsTab';

describe('PluginDocsTab', () => {
  it('shows an info alert linking to grafana.com when docs exist only for a newer version', () => {
    render(<PluginDocsTab pluginId="test-plugin" kind="newer-only" version="1.1.0" />);

    expect(screen.getByRole('status')).toHaveTextContent('Documentation is available for a newer version');
    const link = screen.getByRole('link', { name: /View the documentation on grafana.com/ });
    expect(link).toHaveAttribute('href', 'https://grafana.com/grafana/plugins/test-plugin/');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noreferrer');
  });

  it('renders nothing for docs', () => {
    const { container } = render(<PluginDocsTab pluginId="test-plugin" kind="docs" version="1.0.0" />);

    expect(container).toBeEmptyDOMElement();
  });
});
