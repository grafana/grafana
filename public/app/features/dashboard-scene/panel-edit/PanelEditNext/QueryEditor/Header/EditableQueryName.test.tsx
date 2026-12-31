import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';

import { selectors } from '@grafana/e2e-selectors';
import { type DataQuery } from '@grafana/schema';

import { EditableQueryName } from './EditableQueryName';

function getQuery(refId: string): DataQuery {
  return { refId, datasource: { type: 'test', uid: 'test' } };
}

// Keyed by refId like ContentHeader, so committing a rename remounts the name.
function KeyedQueryName({ initialQueries }: { initialQueries: DataQuery[] }) {
  const [queries, setQueries] = useState(initialQueries);
  const query = queries[0];

  return (
    <EditableQueryName
      key={query.refId}
      query={query}
      queries={queries}
      onQueryUpdate={(updated, originalRefId) =>
        setQueries((current) => current.map((q) => (q.refId === originalRefId ? updated : q)))
      }
    />
  );
}

describe('EditableQueryName', () => {
  it('exposes the e2e selector for the query name button', () => {
    const queryA = getQuery('A');

    render(<EditableQueryName query={queryA} queries={[queryA]} onQueryUpdate={jest.fn()} />);

    expect(screen.getByTestId(selectors.components.QueryEditorNext.queryName)).toBe(
      screen.getByRole('button', { name: /edit query name/i })
    );
  });

  it('labels the rename input and describes it with the validation error', async () => {
    const queryA = getQuery('A');
    const queryB = getQuery('B');
    const user = userEvent.setup();

    render(<EditableQueryName query={queryA} queries={[queryA, queryB]} onQueryUpdate={jest.fn()} />);

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    const input = screen.getByRole('textbox', { name: 'Query name' });
    await user.clear(input);
    await user.type(input, 'B');

    expect(input).toHaveAccessibleDescription('Query name already exists');
  });

  it('returns focus to the rename button after Escape abandons the edit', async () => {
    const onQueryUpdate = jest.fn();
    const queryA = getQuery('A');
    const user = userEvent.setup();

    render(<EditableQueryName query={queryA} queries={[queryA]} onQueryUpdate={onQueryUpdate} />);

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    await user.type(screen.getByRole('textbox', { name: 'Query name' }), 'C{Escape}');

    expect(screen.getByRole('button', { name: /edit query name/i })).toHaveFocus();
    expect(onQueryUpdate).not.toHaveBeenCalled();
  });

  it('returns focus to the rename button after Enter commits, although the new refId remounts it', async () => {
    const user = userEvent.setup();

    render(<KeyedQueryName initialQueries={[getQuery('A')]} />);

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    const input = screen.getByRole('textbox', { name: 'Query name' });
    await user.clear(input);
    await user.type(input, 'C{Enter}');

    const button = screen.getByRole('button', { name: /edit query name/i });
    expect(button).toHaveTextContent('C');
    expect(button).toHaveFocus();
  });

  it('leaves focus on the next element when tabbing away commits the rename', async () => {
    const user = userEvent.setup();

    render(
      <>
        <KeyedQueryName initialQueries={[getQuery('A')]} />
        <button type="button">Next</button>
      </>
    );

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    const input = screen.getByRole('textbox', { name: 'Query name' });
    await user.clear(input);
    await user.type(input, 'C');
    await user.tab();

    expect(screen.getByRole('button', { name: /edit query name/i })).toHaveTextContent('C');
    expect(screen.getByRole('button', { name: 'Next' })).toHaveFocus();
  });

  it('saves rename on blur when focus does not move to a sidebar card', async () => {
    const onQueryUpdate = jest.fn();
    const queryA = getQuery('A');
    const queryB = getQuery('B');
    const user = userEvent.setup();

    render(<EditableQueryName query={queryA} queries={[queryA, queryB]} onQueryUpdate={onQueryUpdate} />);

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    const input = screen.getByTestId('query-name-input');
    await user.clear(input);
    await user.type(input, 'C');

    fireEvent.blur(input);

    expect(onQueryUpdate).toHaveBeenCalledWith({ ...queryA, refId: 'C' }, 'A');
  });

  it('discards draft rename when blur is caused by clicking a sidebar card', async () => {
    const onQueryUpdate = jest.fn();
    const queryA = getQuery('A');
    const queryB = getQuery('B');
    const user = userEvent.setup();

    render(<EditableQueryName query={queryA} queries={[queryA, queryB]} onQueryUpdate={onQueryUpdate} />);

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    const input = screen.getByTestId('query-name-input');
    await user.clear(input);
    await user.type(input, 'C');

    const sidebarCard = document.createElement('button');
    sidebarCard.setAttribute('data-query-sidebar-card', 'B');
    document.body.appendChild(sidebarCard);

    fireEvent.mouseDown(sidebarCard);
    fireEvent.blur(input, { relatedTarget: sidebarCard });

    expect(onQueryUpdate).not.toHaveBeenCalled();
    expect(screen.queryByTestId('query-name-input')).not.toBeInTheDocument();

    document.body.removeChild(sidebarCard);
  });

  it('exits editing mode when selected query changes via keyed remount', async () => {
    const onQueryUpdate = jest.fn();
    const queryA = getQuery('A');
    const queryB = getQuery('B');
    const user = userEvent.setup();

    const { rerender } = render(
      <EditableQueryName key={queryA.refId} query={queryA} queries={[queryA, queryB]} onQueryUpdate={onQueryUpdate} />
    );

    await user.click(screen.getByRole('button', { name: /edit query name/i }));
    expect(screen.getByTestId('query-name-input')).toBeInTheDocument();

    rerender(
      <EditableQueryName key={queryB.refId} query={queryB} queries={[queryA, queryB]} onQueryUpdate={onQueryUpdate} />
    );

    expect(screen.queryByTestId('query-name-input')).not.toBeInTheDocument();
    expect(screen.getByText('B')).toBeInTheDocument();
    expect(onQueryUpdate).not.toHaveBeenCalled();
  });
});
