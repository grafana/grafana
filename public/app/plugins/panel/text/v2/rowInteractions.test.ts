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
