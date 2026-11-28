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
