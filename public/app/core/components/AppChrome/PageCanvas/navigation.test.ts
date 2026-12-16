import { moveTabId } from './navigation';

describe('moveTabId', () => {
  it('places a tab before or after another', () => {
    expect(moveTabId(['a', 'b', 'c'], 'a', 'c', true)).toEqual(['b', 'c', 'a']);
    expect(moveTabId(['a', 'b', 'c'], 'c', 'a', false)).toEqual(['c', 'a', 'b']);
    expect(moveTabId(['a', 'b', 'c'], 'b', 'b', true)).toEqual(['a', 'b', 'c']);
  });
});
