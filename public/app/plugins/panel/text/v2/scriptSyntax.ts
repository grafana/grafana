import { parse } from '@babel/parser';

import { MAX_SOURCE_CHARS } from './limits';

export function scriptDiagnostic(source: string) {
  if (source.length > MAX_SOURCE_CHARS) {
    return { from: MAX_SOURCE_CHARS, to: source.length, message: 'Script source exceeds 100,000 characters' };
  }
  try {
    parse(source, { sourceType: 'script', plugins: ['typescript'], allowReturnOutsideFunction: true });
  } catch (error) {
    const pos = error instanceof Error && 'pos' in error && typeof error.pos === 'number' ? error.pos : 0;
    return {
      from: Math.min(pos, Math.max(source.length - 1, 0)),
      to: Math.min(pos + 1, source.length),
      message: error instanceof Error ? error.message : 'Invalid script syntax',
    };
  }
  return undefined;
}
