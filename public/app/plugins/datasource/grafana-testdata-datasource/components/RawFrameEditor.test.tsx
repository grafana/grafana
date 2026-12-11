import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { TestDataQueryType } from '../dataquery';
import { type TestDataDataSource } from '../datasource';

import { RawFrameEditor } from './RawFrameEditor';

const query = { refId: 'A', scenarioId: TestDataQueryType.RawFrame, rawFrameContent: '[]' };
const ds = {} as TestDataDataSource;

describe('RawFrameEditor', () => {
  beforeEach(() => {
    jest.spyOn(console, 'log').mockImplementation(() => {});
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('converts pasted panel JSON on blur and shows the converted frames with a warning', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    const { rerender } = render(<RawFrameEditor query={query} onChange={onChange} ds={ds} />);
    const editor = await screen.findByRole('textbox', { name: 'Raw frame content' });

    await user.click(editor);
    await user.keyboard('{Control>}a{/Control}');
    await user.paste('{"state":"Done","series":[{"fields":[{"name":"v","type":"number","values":[1,2]}]}]}');
    await user.click(document.body);

    expect(await screen.findByRole('alert', { name: 'Converted to direct frame result' })).toBeInTheDocument();
    const converted = `[
  {
    "fields": [
      {
        "name": "v",
        "type": "number",
        "config": {},
        "values": [
          1,
          2
        ]
      }
    ]
  }
]`;
    expect(onChange).toHaveBeenCalledWith({ ...query, rawFrameContent: converted });

    rerender(<RawFrameEditor query={{ ...query, rawFrameContent: converted }} onChange={onChange} ds={ds} />);
    await waitFor(() => expect(editor).toHaveTextContent('"config": {}'));
    expect(editor).not.toHaveTextContent('"state"');
  });

  it('keeps invalid JSON in the editor with an error instead of applying it', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<RawFrameEditor query={query} onChange={onChange} ds={ds} />);
    const editor = await screen.findByRole('textbox', { name: 'Raw frame content' });

    await user.click(editor);
    await user.keyboard('{Control>}a{/Control}');
    await user.paste('[{"fields": ');
    await user.click(document.body);

    expect(
      await screen.findByRole('alert', { name: 'Enter JSON array of data frames (or raw query results body)' })
    ).toBeInTheDocument();
    expect(editor).toHaveTextContent('[{"fields":');
    expect(onChange).not.toHaveBeenCalled();
  });
});
