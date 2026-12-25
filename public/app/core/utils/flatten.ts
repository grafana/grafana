// Copyright (c) 2014, Hugh Kennedy
// Based on code from https://github.com/hughsk/flat/blob/master/index.js
//
export default function flatten(
  target: object,
  opts?: { delimiter?: string; maxDepth?: number; safe?: boolean }
): Record<string, unknown> {
  opts = opts || {};

  const delimiter = opts.delimiter || '.';
  // Without an explicit maxDepth the whole object is flattened.
  const maxDepth = opts.maxDepth || Infinity;
  const output: Record<string, unknown> = {};

  // depth is passed down the recursion (instead of being a shared counter) so that
  // sibling branches are flattened to the same depth.
  function step(object: object, prev: string | null, currentDepth: number) {
    Object.entries(object).forEach(([key, value]) => {
      const isarray = opts?.safe && Array.isArray(value);
      const type = Object.prototype.toString.call(value);
      const isobject = type === '[object Object]';

      const newKey = prev ? prev + delimiter + key : key;

      if (!isarray && isobject && Object.keys(value).length && currentDepth < maxDepth) {
        return step(value, newKey, currentDepth + 1);
      }

      output[newKey] = value;
    });
  }

  step(target, null, 1);

  return output;
}
