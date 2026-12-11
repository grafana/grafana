import userEvent from '@testing-library/user-event';
import { render, screen } from 'test/test-utils';

import { PluginExtensionTypes } from '@grafana/data';

import { ToolbarExtensionPointMenu } from './ToolbarExtensionPointMenu';
import { NOTEBOOK_PICKER_EXTENSION_ID, RECENT_NOTEBOOK_EXTENSION_ID } from './getExploreExtensionConfigs';

describe('ToolbarExtensionPointMenu', () => {
  it('reveals only the recent notebook label when it overflows', async () => {
    const user = userEvent.setup();
    const title = 'Add to last notebook: Incident investigation across us-east, eu-west, and ap-south clusters';
    const pickerTitle = 'Add to new or existing notebook…';
    const otherTitle = 'A long action from an installed plugin that is otherwise unrelated to notebook capture';

    render(
      <ToolbarExtensionPointMenu
        extensions={[
          {
            id: NOTEBOOK_PICKER_EXTENSION_ID,
            pluginId: 'grafana',
            type: PluginExtensionTypes.link,
            title: pickerTitle,
            description: 'Open the notebook picker',
            onClick: jest.fn(),
          },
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
    expect(screen.getByRole('menuitem', { name: pickerTitle })).toHaveTextContent(pickerTitle);
    for (const label of [title, shortPluginLabel]) {
      Object.defineProperty(screen.getByText(label), 'scrollWidth', { value: 300 });
    }
    await user.hover(screen.getByRole('menuitem', { name: title }));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(title);

    await user.hover(pluginRow);
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  });
});
