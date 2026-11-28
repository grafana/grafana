import { render, screen } from '@testing-library/react';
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

  const setupNested = (activeId?: string) =>
    render(
      <TestProvider>
        <SectionNav
          label="Section"
          groups={[{ id: 'group', text: 'AI', children: [plugin, other] }]}
          activeId={activeId}
        />
      </TestProvider>
    );

  it('is collapsed when it does not contain the current page, and links to its first page', () => {
    setupNested('hub/other');
    expect(screen.getByRole('link', { name: 'Assistant' })).toHaveAttribute('href', '/a/ai/home');
    expect(screen.getByRole('button', { name: 'Toggle Assistant' })).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('link', { name: 'Rules' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Other' })).toHaveAttribute('aria-current', 'page');
  });

  it('is expanded around the current page, which is the only one marked', () => {
    setupNested('hub/ai/skills');
    expect(screen.getByRole('button', { name: 'Toggle Assistant' })).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('link', { name: 'Skills' })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('link', { name: 'Rules' })).not.toHaveAttribute('aria-current');
    expect(screen.getByRole('link', { name: 'Assistant' })).not.toHaveAttribute('aria-current');
    expect(screen.getByRole('heading', { name: 'Customize' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Overview' })).toBeInTheDocument();
    expect(screen.queryByText('Rules alias')).not.toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: 'Rules' })).toHaveLength(1);
  });

  it('opens and closes from the keyboard', async () => {
    setupNested('hub/other');
    const toggle = screen.getByRole('button', { name: 'Toggle Assistant' });
    await userEvent.tab();
    await userEvent.tab();
    expect(toggle).toHaveFocus();

    await userEvent.keyboard('{Enter}');
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('link', { name: 'Rules' })).toBeInTheDocument();

    await userEvent.keyboard(' ');
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('link', { name: 'Rules' })).not.toBeInTheDocument();
  });

  it('keeps a plugin past the fold listed when it contains the current page', () => {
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
    expect(screen.getByRole('link', { name: 'Rules' })).toHaveAttribute('aria-current', 'page');
  });
});
