import { readFileSync } from 'fs';
import { join } from 'path';

const colourLiteral = /#[0-9a-f]{3,8}\b|\brgba?\(|\bhsla?\(/i;

describe('docs styling', () => {
  it.each(['styles.ts', 'renderDocHast.tsx'])('%s only uses theme tokens for colours', (file) => {
    const source = readFileSync(join(__dirname, file), 'utf8');

    expect(source).not.toMatch(colourLiteral);
  });
});
