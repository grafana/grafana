import { jsonBrackets } from './bracketHighlighting';

it('pairs objects and arrays by nesting depth', () => {
  expect(jsonBrackets('{"a":[{}]}')).toEqual([
    { offset: 0, depth: 0, partner: 9 },
    { offset: 5, depth: 1, partner: 8 },
    { offset: 6, depth: 2, partner: 7 },
    { offset: 7, depth: 2, partner: 6 },
    { offset: 8, depth: 1, partner: 5 },
    { offset: 9, depth: 0, partner: 0 },
  ]);
});

it('ignores brackets and escaped quotes inside strings', () => {
  expect(jsonBrackets('{"x":"{\\\"["}')).toEqual([
    { offset: 0, depth: 0, partner: 11 },
    { offset: 11, depth: 0, partner: 0 },
  ]);
});

it('tolerates incomplete JSON while typing and bounds large documents', () => {
  expect(jsonBrackets('{"a":[')).toEqual([
    { offset: 0, depth: 0 },
    { offset: 5, depth: 1 },
  ]);
  expect(jsonBrackets('['.repeat(100_001))).toEqual([]);
  expect(jsonBrackets('[]'.repeat(1001))).toEqual([]);
});
