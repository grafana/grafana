import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ComponentProps, useCallback, useState } from 'react';

import { type GraphiteDatasource } from '../datasource';
import { type GraphiteQuery } from '../types';

import { AnnotationEditor } from './AnnotationsEditor';

type EditorProps = ComponentProps<typeof AnnotationEditor>;

function setup(initialQuery: Partial<GraphiteQuery> = {}) {
  // Records the query each preview run used
  const runs: GraphiteQuery[] = [];
  const onChange = jest.fn();

  // Like the annotation editor, the parent passes the committed query back down and builds onRunQuery from it
  function Parent() {
    const [query, setQuery] = useState<GraphiteQuery>({ refId: 'Anno', ...initialQuery });
    const onRunQuery = useCallback(() => runs.push(query), [query]);
    const props = {
      query,
      datasource: {} as GraphiteDatasource,
      onChange: (q: GraphiteQuery) => {
        onChange(q);
        setQuery(q);
      },
      onRunQuery,
    } as unknown as EditorProps;

    return <AnnotationEditor {...props} />;
  }

  render(<Parent />);

  return { runs, onChange, user: userEvent.setup() };
}

describe('Graphite AnnotationEditor', () => {
  it('refreshes the preview with the new target when the query input loses focus', async () => {
    const { runs, onChange, user } = setup({ target: 'old.metric' });
    const input = screen.getByPlaceholderText(/statsd.application/);

    await user.clear(input);
    await user.type(input, 'new.metric');
    expect(runs).toHaveLength(0);

    await user.tab();

    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ target: 'new.metric' }));
    expect(runs).toEqual([expect.objectContaining({ target: 'new.metric' })]);
  });

  it('does not run the query when the query input loses focus without a change', async () => {
    const { runs, user } = setup({ target: 'same.metric' });

    await user.click(screen.getByPlaceholderText(/statsd.application/));
    await user.tab();

    expect(runs).toHaveLength(0);
  });

  it('refreshes the preview with the new tags when a tag is added', async () => {
    const { runs, onChange, user } = setup();

    await user.type(screen.getByPlaceholderText('Example: event_tag'), 'deploy{enter}');

    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ tags: ['deploy'] }));
    expect(runs).toEqual([expect.objectContaining({ tags: ['deploy'] })]);
  });
});
