import { forEachDiagnostic } from '@codemirror/lint';
import { EditorView } from '@codemirror/view';
import { screen, waitFor } from '@testing-library/react';
import { render } from 'test/test-utils';

import gloom from '@grafana/data/themes/definitions/gloom.json';
import { mockBoundingClientRect } from '@grafana/test-utils';
import { configureStore } from 'app/store/configureStore';

import ThemePlayground from './ThemePlayground';

async function replaceEditorText(user: ReturnType<typeof render>['user'], text: string) {
  await user.click(await screen.findByRole('textbox', { name: 'Theme JSON' }));
  await user.keyboard('{Control>}a{/Control}');
  await user.paste(text);
}

function getEditorState() {
  return EditorView.findFromDOM(screen.getByRole('textbox', { name: 'Theme JSON' }))!.state;
}

describe('ThemePlayground', () => {
  beforeAll(() => {
    mockBoundingClientRect();
  });

  it('applies the edited theme to the preview when the editor loses focus and keeps the edited text', async () => {
    const { user } = render(<ThemePlayground />);
    const edited = JSON.stringify({
      name: 'Edited',
      id: 'edited',
      colors: { mode: 'dark', primary: { main: '#123456' } },
    });
    await replaceEditorText(user, edited);
    expect(getEditorState().doc.toString()).toBe(edited);
    expect(screen.queryByText('#123456')).not.toBeInTheDocument();

    await user.click(document.body);

    expect(await screen.findByRole('row', { name: /^primary #123456 / }, { timeout: 5000 })).toBeInTheDocument();
    expect(getEditorState().doc.toString()).toBe(edited);
  });

  it('shows an error notification when the editor loses focus with invalid JSON', async () => {
    const store = configureStore();
    const { user } = render(<ThemePlayground />, { store });
    await replaceEditorText(user, '{"name": "Broken",');

    await user.click(document.body);

    await waitFor(() =>
      expect(Object.values(store.getState().appNotifications.byId)).toEqual([
        expect.objectContaining({ title: 'Failed to parse JSON', severity: 'error' }),
      ])
    );
  });

  it('shows schema diagnostics while editing, before the editor loses focus', async () => {
    const { user } = render(<ThemePlayground />);
    await replaceEditorText(user, JSON.stringify({ name: 'Edited', id: 'edited', colors: { mode: 'blue' } }));

    await waitFor(
      () => {
        const messages: string[] = [];
        forEachDiagnostic(getEditorState(), ({ message }) => messages.push(message));
        expect(messages).toEqual(['Expected given value `blue` in `/colors/mode` to be one of `["light","dark"]`']);
      },
      { timeout: 3000 }
    );
    expect(screen.getByRole('textbox', { name: 'Theme JSON' })).toHaveFocus();
  });

  it('replaces the editor text with the selected base theme', async () => {
    const { user } = render(<ThemePlayground />);
    await screen.findByRole('textbox', { name: 'Theme JSON' });
    expect(JSON.parse(getEditorState().doc.toString())).toEqual({ name: 'Dark', id: 'dark', colors: { mode: 'dark' } });

    await user.click(screen.getByRole('combobox', { name: 'Base theme' }));
    await user.click(await screen.findByRole('option', { name: 'Gloom' }));

    await waitFor(() => expect(JSON.parse(getEditorState().doc.toString())).toEqual(gloom));
  });
});
