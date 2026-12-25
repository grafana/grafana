import { formatForCodeEditor } from './TableCellInspectorFormatters';

describe('formatForCodeEditor', () => {
  it('preserves 64-bit integers in JSON strings', () => {
    expect(formatForCodeEditor('{"id": 1443013704198389760}')).toBe('{\n  "id": 1443013704198389760\n}');
  });

  it('keeps the last value for duplicate keys without rounding other numbers', () => {
    expect(formatForCodeEditor('{"a": 1, "a": 2, "id": 10000000000000001}')).toBe(
      '{\n  "a": 2,\n  "id": 10000000000000001\n}'
    );
  });

  it('does not throw on deeply nested JSON strings', () => {
    const depth = 5000;
    const text = '['.repeat(depth) + '1' + ']'.repeat(depth);
    expect(() => formatForCodeEditor(text)).not.toThrow();
  });
});
