/**
 * Freezes plain data in place, nested objects and arrays included, so one cached answer can be shared with every
 * caller. Map and Set entries stay changeable.
 */
export function deepFreeze<T>(value: T): T {
  freeze(value, new WeakSet());
  return value;
}

function freeze(value: unknown, visited: WeakSet<object>): void {
  if (typeof value !== 'object' || value === null || visited.has(value)) {
    return;
  }
  visited.add(value);
  for (const child of Object.values(value)) {
    freeze(child, visited);
  }
  Object.freeze(value);
}
