import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { TestDataQueryType } from '../dataquery';
import { type TestDataDataSource } from '../datasource';

import { CSVContentEditor } from './CSVContentEditor';

const query = { refId: 'A', scenarioId: TestDataQueryType.CSVContent, csvContent: 'a,b' };
const ds = {} as TestDataDataSource;

describe('CSVContentEditor', () => {
  it('applies CSV edits on blur and Ctrl+S, not while editing', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    render(<CSVContentEditor query={query} onChange={onChange} ds={ds} />);
    const editor = await screen.findByRole('textbox', { name: 'CSV content' });

    await user.click(editor);
    await user.keyboard('{Control>}a{/Control}');
    await user.paste('time,value\n1,2');
    expect(editor).toHaveTextContent('time,value1,2');
    expect(onChange).not.toHaveBeenCalled();

    await user.click(document.body);
    expect(onChange).toHaveBeenCalledWith({ ...query, csvContent: 'time,value\n1,2' });

    await user.click(editor);
    await user.keyboard('{Control>}a{/Control}');
    await user.paste('time,value\n3,4');
    await user.keyboard('{Control>}s{/Control}');
    expect(onChange).toHaveBeenLastCalledWith({ ...query, csvContent: 'time,value\n3,4' });
    expect(onChange).toHaveBeenCalledTimes(2);
  });

  it('applies the edit on Escape instead of passing Escape on to page shortcuts', async () => {
    const user = userEvent.setup();
    const onChange = jest.fn();
    const onPageKeyDown = jest.fn();
    document.addEventListener('keydown', onPageKeyDown);
    render(<CSVContentEditor query={query} onChange={onChange} ds={ds} />);
    const editor = await screen.findByRole('textbox', { name: 'CSV content' });

    await user.click(editor);
    await user.keyboard('{Control>}a{/Control}');
    await user.paste('x,y');
    await user.keyboard('{Escape}');
    document.removeEventListener('keydown', onPageKeyDown);

    expect(onChange).toHaveBeenCalledWith({ ...query, csvContent: 'x,y' });
    expect(editor).not.toHaveFocus();
    expect(onPageKeyDown).not.toHaveBeenCalledWith(expect.objectContaining({ key: 'Escape' }));
  });
});
