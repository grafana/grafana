import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TestProvider } from 'test/helpers/TestProvider';

import { type NavModelItem } from '@grafana/data';

import { SECTION_NAV_GROUP_LIMIT, SectionNav } from './SectionNav';

const group = (count: number): NavModelItem => ({
  id: 'group',
  text: 'Topic',
  children: Array.from({ length: count }, (_, index) => ({
    id: `item-${index}`,
    text: `Item ${index}`,
    url: `/item/${index}`,
  })),
});

const setup = (count: number, activeId?: string) =>
  render(
    <TestProvider>
      <SectionNav label="Section" groups={[group(count)]} activeId={activeId} />
    </TestProvider>
  );

describe('SectionNav', () => {
  it('lists a short group in full, with no toggle', () => {
    setup(SECTION_NAV_GROUP_LIMIT);
    expect(screen.getAllByRole('link')).toHaveLength(SECTION_NAV_GROUP_LIMIT);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('folds a long group after the limit and unfolds it on request', async () => {
    setup(SECTION_NAV_GROUP_LIMIT + 5);
    expect(screen.getAllByRole('link')).toHaveLength(SECTION_NAV_GROUP_LIMIT);

    await userEvent.click(screen.getByRole('button', { name: 'Show 5 more' }));
    expect(screen.getAllByRole('link')).toHaveLength(SECTION_NAV_GROUP_LIMIT + 5);
    expect(screen.getByRole('button', { name: 'Show fewer' })).toHaveAttribute('aria-expanded', 'true');
  });

  it('keeps the current page listed when it is past the fold', () => {
    setup(SECTION_NAV_GROUP_LIMIT + 5, `item-${SECTION_NAV_GROUP_LIMIT + 2}`);
    expect(screen.getByRole('link', { name: `Item ${SECTION_NAV_GROUP_LIMIT + 2}` })).toHaveAttribute(
      'aria-current',
      'page'
    );
    expect(screen.getByRole('button', { name: 'Show 4 more' })).toBeInTheDocument();
  });
});

describe('SectionNav items that are not listed', () => {
  it('skips items hidden from tabs, and still lists the rest', () => {
    render(
      <TestProvider>
        <SectionNav
          label="Section"
          groups={[
            {
              id: 'group',
              text: 'Topic',
              children: [
                { id: 'a', text: 'Listed', url: '/a' },
                { id: 'b', text: 'Hidden', url: '/b', hideFromTabs: true },
              ],
            },
          ]}
        />
      </TestProvider>
    );
    expect(screen.getByRole('link', { name: 'Listed' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Hidden' })).not.toBeInTheDocument();
  });
});

describe('SectionNav with a plugin that has sections', () => {
  const plugin: NavModelItem = {
    id: 'hub/ai',
    text: 'Assistant',
    children: [
      { id: 'hub/ai/home', text: 'Overview', url: '/a/ai/home' },
      {
        id: 'hub/ai/section/custom',
        text: 'Customize',
        children: [
          {
            id: 'hub/ai/rules',
            text: 'Rules',
            url: '/a/ai/rules',
            children: [
              { id: 'hub/ai/rules/path/0', text: 'Rules alias', url: '/a/ai/agent-rules', hideFromTabs: true },
            ],
          },
          { id: 'hub/ai/skills', text: 'Skills', url: '/a/ai/skills' },
        ],
      },
    ],
  };
  const other: NavModelItem = { id: 'hub/other', text: 'Other', url: '/a/other' };
  const second: NavModelItem = {
    id: 'hub/two',
    text: 'Second',
    children: [{ id: 'hub/two/page', text: 'Second page', url: '/a/two/page' }],
  };
  const groups = [{ id: 'group', text: 'AI', children: [plugin, other, second] }];

  const setupNested = (activeId?: string) => {
    const view = render(
      <TestProvider>
        <SectionNav label="Section" groups={groups} activeId={activeId} />
      </TestProvider>
    );
    const change = (next?: string) =>
      view.rerender(
        <TestProvider>
          <SectionNav label="Section" groups={groups} activeId={next} />
        </TestProvider>
      );
    return { ...view, change };
  };

  it('lists the plugin as a row that leads to its first page, without its pages', () => {
    setupNested('hub/other');
    expect(screen.getByRole('link', { name: 'Assistant' })).toHaveAttribute('href', '/a/ai/home');
    expect(screen.queryByRole('link', { name: 'Rules' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Customize' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Other' })).toHaveAttribute('aria-current', 'page');
  });

  it('shows only the plugin, its sections and the current page when the page is inside it', () => {
    setupNested('hub/ai/skills');
    expect(screen.getByRole('button', { name: 'All settings' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Assistant' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Customize' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Skills' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('link', { name: 'Rules' })).not.toHaveAttribute('aria-current');
    expect(screen.getByRole('link', { name: 'Overview' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Other' })).not.toBeInTheDocument();
    expect(screen.queryByText('Rules alias')).not.toBeInTheDocument();
  });

  it('goes back to the list without navigating, and puts focus on the plugin row', async () => {
    setupNested('hub/ai/skills');
    await userEvent.click(screen.getByRole('button', { name: 'All settings' }));

    expect(screen.getByRole('link', { name: 'Other' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'All settings' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Assistant' })).toHaveFocus();
  });

  it('goes back from the keyboard', async () => {
    setupNested('hub/ai/skills');
    screen.getByRole('button', { name: 'All settings' }).focus();
    await userEvent.keyboard('{Enter}');
    expect(screen.getByRole('link', { name: 'Assistant' })).toHaveFocus();
  });

  it('shows the plugin pages again when the plugin row is picked', async () => {
    const { change } = setupNested('hub/ai/skills');
    await userEvent.click(screen.getByRole('button', { name: 'All settings' }));
    await userEvent.click(screen.getByRole('link', { name: 'Assistant' }));
    // The click leads to the plugin's first page
    change('hub/ai/home');

    expect(screen.getByRole('button', { name: 'All settings' })).toBeInTheDocument();
  });

  it('shows the plugin pages again when the current page moves to another plugin, and when it comes back', async () => {
    const { change } = setupNested('hub/ai/skills');
    await userEvent.click(screen.getByRole('button', { name: 'All settings' }));

    change('hub/two/page');
    expect(screen.getByRole('heading', { name: 'Second' })).toBeInTheDocument();

    change('hub/ai/rules');
    expect(screen.getByRole('heading', { name: 'Assistant' })).toBeInTheDocument();
  });

  it('keeps the list when the current page leaves the plugin for a plain page', async () => {
    const { change } = setupNested('hub/ai/skills');
    change('hub/other');
    expect(screen.getByRole('link', { name: 'Assistant' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'All settings' })).not.toBeInTheDocument();
  });

  it('keeps a plugin past the fold listed when it contains the current page, in the list', async () => {
    const filler = Array.from({ length: SECTION_NAV_GROUP_LIMIT }, (_, index) => ({
      id: `f${index}`,
      text: `Filler ${index}`,
      url: `/f/${index}`,
    }));
    render(
      <TestProvider>
        <SectionNav
          label="Section"
          groups={[{ id: 'group', text: 'AI', children: [...filler, plugin] }]}
          activeId="hub/ai/rules"
        />
      </TestProvider>
    );
    await userEvent.click(screen.getByRole('button', { name: 'All settings' }));
    expect(screen.getByRole('link', { name: 'Assistant' })).toBeInTheDocument();
  });

  it('renders the header above the list, inside the landmark, and leaves the list out while it is hidden', () => {
    const view = (listHidden: boolean) => (
      <TestProvider>
        <SectionNav label="Section" groups={groups} header={<input aria-label="Search" />} listHidden={listHidden} />
      </TestProvider>
    );
    const { rerender } = render(view(false));
    const nav = screen.getByRole('navigation', { name: 'Section' });
    expect(within(nav).getByRole('textbox', { name: 'Search' })).toBeInTheDocument();
    expect(within(nav).getByRole('link', { name: 'Other' })).toBeInTheDocument();

    rerender(view(true));
    expect(within(nav).getByRole('textbox', { name: 'Search' })).toBeInTheDocument();
    expect(within(nav).queryByRole('link', { name: 'Other' })).not.toBeInTheDocument();
  });
});

describe('SectionNav with a container of plain pages', () => {
  const dataSources: NavModelItem = {
    id: 'hub/ds',
    text: 'Data sources',
    icon: 'database',
    children: [
      { id: 'hub/ds/list', text: 'All data sources', url: '/connections/datasources' },
      { id: 'hub/ds/a', text: 'Prometheus prod', img: '/logo.svg', url: '/connections/datasources/edit/a' },
    ],
  };
  const groups = [
    { id: 'g', text: 'Plugins and data', children: [dataSources, { id: 'p', text: 'Plugins', url: '/p' }] },
  ];

  it('is a row in the list, and the scoped view lists its pages flat with the current one marked', () => {
    const { rerender } = render(
      <TestProvider>
        <SectionNav label="Section" groups={groups} activeId="p" />
      </TestProvider>
    );
    expect(screen.getByRole('link', { name: 'Data sources' })).toHaveAttribute('href', '/connections/datasources');
    expect(screen.queryByRole('link', { name: 'Prometheus prod' })).not.toBeInTheDocument();

    rerender(
      <TestProvider>
        <SectionNav label="Section" groups={groups} activeId="hub/ds/a" />
      </TestProvider>
    );
    expect(screen.getByRole('button', { name: 'All settings' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Prometheus prod' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('link', { name: 'All data sources' })).not.toHaveAttribute('aria-current');
    expect(screen.queryByRole('link', { name: 'Plugins' })).not.toBeInTheDocument();
  });
});
