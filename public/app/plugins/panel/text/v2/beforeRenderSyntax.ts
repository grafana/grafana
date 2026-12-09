import { parse } from '@babel/parser';

export function beforeRenderDiagnostic(source: string) {
  if (source.length > 100_000) {
    return { from: 100_000, to: source.length, message: 'Before-render source exceeds 100,000 characters' };
  }
  try {
    parse(source, { sourceType: 'script', plugins: ['typescript'], allowReturnOutsideFunction: true });
  } catch (error) {
    const pos = error instanceof Error && 'pos' in error && typeof error.pos === 'number' ? error.pos : 0;
    return {
      from: Math.min(pos, Math.max(source.length - 1, 0)),
      to: Math.min(pos + 1, source.length),
      message: error instanceof Error ? error.message : 'Invalid before-render syntax',
    };
  }
  return undefined;
}
