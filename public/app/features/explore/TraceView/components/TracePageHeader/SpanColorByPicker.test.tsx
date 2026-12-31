import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { TAG } from '@grafana/o11y-ds-frontend';
import { mockComboboxRect } from '@grafana/test-utils';

import { getTraceTagKeys, SpanColorByPicker } from './SpanColorByPicker';
import { trace } from './mocks';

mockComboboxRect();

describe('SpanColorByPicker', () => {
  it('lists the attribute keys of the trace once each, sorted', () => {
    expect(getTraceTagKeys(trace)).toEqual(['http.method', 'http.status_code', 'http.url']);
  });

  it('colors spans by the chosen attribute', async () => {
    const onChange = jest.fn();
    render(<SpanColorByPicker trace={trace} spanBarOptions={undefined} onChange={onChange} />);

    await userEvent.click(screen.getByRole('combobox', { name: 'Color by' }));
    await userEvent.click(await screen.findByRole('option', { name: 'http.method' }));

    expect(onChange).toHaveBeenCalledWith({ colorBy: TAG, colorTag: 'http.method' });
  });
});
