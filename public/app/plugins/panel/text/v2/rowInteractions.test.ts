import { createRowInteractions } from './rowInteractions';

it('sends only boolean visibility for the clicked row and rejects a guest update for a sibling', () => {
  const evaluate = jest
    .fn()
    .mockReturnValueOnce('[{"row":0,"hidden":true},{"row":1,"hidden":true}]')
    .mockReturnValueOnce('[{"row":1,"hidden":false,"url":"ignored"}]')
    .mockReturnValueOnce('[{"row":0,"hidden":false}]');
  const warn = jest.fn();
  const session = createRowInteractions(['one', 'two'], () => true, evaluate, warn);
  session.dispatch({ type: 'mount', rows: [null, null], invalid: false });
  expect(session.dispatch({ type: 'click', row: 1 })).toEqual([{ row: 1, hidden: false }]);
  expect(session.dispatch({ type: 'click', row: 1 })).toEqual([]);
  expect(warn).toHaveBeenCalledWith('script');
  session.dispatch({ type: 'click', row: 1 });
  expect(evaluate).toHaveBeenCalledTimes(3);
});

it('accepts only mounted input names, limits returned values and projects writes onto the protocol', () => {
  const evaluate = jest
    .fn()
    .mockReturnValueOnce('[{"row":0,"hidden":false}]')
    .mockReturnValueOnce('[{"row":0,"hidden":false,"inputs":[{"name":"amount","value":"2","extra":true}]}]')
    .mockReturnValueOnce(
      JSON.stringify([{ row: 0, hidden: false, inputs: [{ name: 'amount', value: 'x'.repeat(513) }] }])
    );
  const warn = jest.fn();
  const session = createRowInteractions([''], () => true, evaluate, warn);
  session.dispatch({
    type: 'mount',
    rows: [{ hidden: false, inputs: [{ name: 'amount', value: '' }] }],
    invalid: false,
  });
  expect(session.dispatch({ type: 'input', row: 0, name: 'other', value: '1' })).toEqual([]);
  expect(evaluate).toHaveBeenCalledTimes(1);
  const input = { type: 'input', row: 0, name: 'amount', value: '1' } as const;
  expect(session.dispatch(input)).toEqual([{ row: 0, hidden: false, inputs: [{ name: 'amount', value: '2' }] }]);
  expect(session.dispatch(input)).toEqual([]);
  expect(warn).toHaveBeenCalledWith('script');
});
