import { render, screen } from '@testing-library/react';
import { TestProvider } from 'test/helpers/TestProvider';

import { type SettingsDestination } from '../types';

import { DestinationCard } from './SettingsOverviewPage';

const destination = (overrides: Partial<SettingsDestination>): SettingsDestination => ({
  id: 'ai/rules',
  pluginId: 'ai',
  pluginName: 'Assistant',
  pageId: 'rules',
  title: 'Rules',
  group: 'ai',
  source: { kind: 'link', url: '/a/ai/rules' },
  ...overrides,
});

const setup = (overrides: Partial<SettingsDestination>) =>
  render(
    <TestProvider>
      <DestinationCard destination={destination(overrides)} />
    </TestProvider>
  );

describe('DestinationCard', () => {
  it('names the plugin and the section of a sectioned page', () => {
    setup({ section: 'custom', sectionTitle: 'Customize' });
    expect(screen.getByText('Assistant · Customize')).toBeInTheDocument();
  });

  it('names only the plugin for a page without a section', () => {
    setup({});
    expect(screen.getByText('Assistant')).toBeInTheDocument();
    expect(screen.queryByText(/·/)).not.toBeInTheDocument();
  });
});
