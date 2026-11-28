import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestProvider } from 'test/helpers/TestProvider';

import { locationService } from '@grafana/runtime';

import { SettingsSidebarSearch } from './SettingsSidebarSearch';
import { type SettingsSearchItem } from './searchIndex';
import { useSettingsSearch } from './useSettingsSearch';

jest.mock('./useSettingsSearch', () => ({ useSettingsSearch: jest.fn() }));

const item = (index: number, overrides: Partial<SettingsSearchItem> = {}): SettingsSearchItem => ({
  id: `r${index}`,
  kind: 'destination',
  title: `Token ${index}`,
  context: 'Assistant · Connectors',
  url: `/a/ai/token-${index}`,
  searchText: { title: '', keywords: '', description: '', context: '' },
  ...overrides,
});

const mockResults = (results: SettingsSearchItem[], indexing = false) =>
  jest.mocked(useSettingsSearch).mockReturnValue({ loading: false, destinations: [], core: [], results, indexing });

const setup = (variant?: 'full' | 'compact') =>
  render(
    <TestProvider>
      <SettingsSidebarSearch variant={variant}>
        <button type="button">Navigation</button>
      </SettingsSidebarSearch>
    </TestProvider>
  );

describe('SettingsSidebarSearch', () => {
  beforeEach(() => mockResults([]));

  it('shows the navigation until there is a query, then the results in its place', async () => {
    mockResults([item(1), item(2, { kind: 'field' })]);
    setup();
    expect(screen.getByRole('button', { name: 'Navigation' })).toBeInTheDocument();

    await userEvent.type(screen.getByRole('textbox', { name: 'Search settings' }), 'tok');
    expect(screen.queryByRole('button', { name: 'Navigation' })).not.toBeInTheDocument();
    expect(screen.getAllByRole('link')).toHaveLength(2);
    expect(screen.getAllByText('Assistant · Connectors')).toHaveLength(2);
    expect(screen.getByText('Setting')).toBeInTheDocument();
    expect(screen.getAllByText('Tok', { selector: 'mark' })).toHaveLength(2);
    expect(screen.getByRole('status')).toHaveTextContent('2 results');
  });

  it('keeps the navigation below the box in the compact variant and puts the results after it', async () => {
    mockResults([item(1)]);
    setup('compact');
    await userEvent.type(screen.getByRole('textbox', { name: 'Search settings' }), 'tok');
    expect(screen.getByRole('button', { name: 'Navigation' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Tok\s?en 1/ })).toBeInTheDocument();
  });

  it('lists ten results and a row to see them all', async () => {
    mockResults(Array.from({ length: 14 }, (_, index) => item(index)));
    setup();
    await userEvent.type(screen.getByRole('textbox', { name: 'Search settings' }), 'tok');

    expect(screen.getAllByRole('link')).toHaveLength(11);
    expect(screen.getByRole('link', { name: 'See all 14 results' })).toHaveAttribute(
      'href',
      '/admin/plugin-settings?q=tok'
    );
  });

  it('says so when nothing matches', async () => {
    setup();
    await userEvent.type(screen.getByRole('textbox', { name: 'Search settings' }), 'zzz');
    expect(screen.getByText('No settings match')).toBeInTheDocument();
  });

  it('clears on escape', async () => {
    setup();
    const box = screen.getByRole('textbox', { name: 'Search settings' });
    await userEvent.type(box, 'tok{Escape}');
    expect(box).toHaveValue('');
    expect(screen.getByRole('button', { name: 'Navigation' })).toBeInTheDocument();
  });

  it('opens the overview with the query on enter', async () => {
    const push = jest.spyOn(locationService, 'push').mockImplementation();
    setup();
    await userEvent.type(screen.getByRole('textbox', { name: 'Search settings' }), 'a b{Enter}');
    expect(push).toHaveBeenCalledWith('/admin/plugin-settings?q=a%20b');
    push.mockRestore();
  });

  it('moves into the results with arrow down, along them, and back to the box with arrow up', async () => {
    mockResults([item(1), item(2)]);
    setup();
    const box = screen.getByRole('textbox', { name: 'Search settings' });
    await userEvent.type(box, 'tok{ArrowDown}');
    expect(screen.getByRole('link', { name: /Tok\s?en 1/ })).toHaveFocus();

    await userEvent.keyboard('{ArrowDown}');
    expect(screen.getByRole('link', { name: /Tok\s?en 2/ })).toHaveFocus();

    await userEvent.keyboard('{ArrowUp}{ArrowUp}');
    expect(box).toHaveFocus();
  });
});
