import Handlebars from 'handlebars';

import { createTextRenderer } from './guestRenderer';
import { MAX_RENDERED_CHARS } from './limits';

it('retains one overflow character so the panel can report truncation', () => {
  const render = createTextRenderer(Handlebars, '{{text}}', '', '');
  const text = 'x'.repeat(MAX_RENDERED_CHARS);
  expect(render(JSON.stringify({ row: { text } }))).toBe(text);
  expect(render(JSON.stringify({ row: { text: text + 'yz' } }))).toBe(text + 'y');
});
