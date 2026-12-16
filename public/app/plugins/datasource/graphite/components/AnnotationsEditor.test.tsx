import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ComponentProps } from 'react';

import { type GraphiteDatasource } from '../datasource';
import { type GraphiteQuery } from '../types';

import { AnnotationEditor } from './AnnotationsEditor';

function setup(query: Partial<GraphiteQuery> = {}) {
  const props = {
    query: { refId: 'Anno', ...query },
    datasource: {} as GraphiteDatasource,
    onChange: jest.fn(),
    onRunQuery: jest.fn(),
  } as unknown as ComponentProps<typeof AnnotationEditor>;

  render(<AnnotationEditor {...props} />);

  return { props, user: userEvent.setup() };
}

describe('Graphite AnnotationEditor', () => {
  it('refreshes the preview with the new target when the query input loses focus', async () => {
    const { props, user } = setup({ target: 'old.metric' });
    const input = screen.getByPlaceholderText(/statsd.application/);

    await user.clear(input);
    await user.type(input, 'new.metric');
    expect(props.onRunQuery).not.toHaveBeenCalled();

    await user.tab();

    expect(props.onChange).toHaveBeenCalledWith(expect.objectContaining({ target: 'new.metric' }));
    expect(props.onRunQuery).toHaveBeenCalledTimes(1);
  });

  it('does not run the query when the query input loses focus without a change', async () => {
    const { props, user } = setup({ target: 'same.metric' });

    await user.click(screen.getByPlaceholderText(/statsd.application/));
    await user.tab();

    expect(props.onRunQuery).not.toHaveBeenCalled();
  });

  it('refreshes the preview when a tag is added', async () => {
    const { props, user } = setup();

    await user.type(screen.getByPlaceholderText('Example: event_tag'), 'deploy{enter}');

    expect(props.onChange).toHaveBeenCalledWith(expect.objectContaining({ tags: ['deploy'] }));
    expect(props.onRunQuery).toHaveBeenCalledTimes(1);
  });
});
