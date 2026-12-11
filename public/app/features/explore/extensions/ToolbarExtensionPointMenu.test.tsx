import userEvent from '@testing-library/user-event';
import { render, screen } from 'test/test-utils';

import { PluginExtensionTypes } from '@grafana/data';

import { ToolbarExtensionPointMenu } from './ToolbarExtensionPointMenu';
import { RECENT_NOTEBOOK_EXTENSION_ID } from './getExploreExtensionConfigs';

describe('ToolbarExtensionPointMenu', () => {
  it('reveals only the recent notebook label when it overflows', async () => {
    const user = userEvent.setup();
    const title =
      'Add to "Incident investigation: intermittent checkout latency across us-east, eu-west, and ap-south clusters"';
    const otherTitle = 'A long action from an installed plugin that is otherwise unrelated to notebook capture';

    render(
      <ToolbarExtensionPointMenu
        extensions={[
          {
            id: RECENT_NOTEBOOK_EXTENSION_ID,
            pluginId: 'grafana',
            type: PluginExtensionTypes.link,
            title,
            description: 'Add to the recent notebook',
            onClick: jest.fn(),
          },
          {
            id: 'external-action',
            pluginId: 'external-app',
            type: PluginExtensionTypes.link,
            title: otherTitle,
            description: 'An external action',
            onClick: jest.fn(),
          },
        ]}
        onSelect={jest.fn()}
      />
    );

    const pluginRow = screen.getByRole('menuitem', { name: otherTitle });
    const shortPluginLabel = 'A long action from an...';
    expect(pluginRow).toHaveTextContent(shortPluginLabel);
    for (const label of [title, shortPluginLabel]) {
      Object.defineProperty(screen.getByText(label), 'scrollWidth', { value: 300 });
    }
    await user.hover(screen.getByRole('menuitem', { name: title }));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(title);

    await user.hover(pluginRow);
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });
});
