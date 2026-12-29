import { createTheme } from '@grafana/data';

import { getElementStyles } from './elements';

describe('getElementStyles', () => {
  it('disables mobile browser text autosizing on html without blocking user zoom', () => {
    const { styles } = getElementStyles(createTheme());

    expect(styles).toMatch(/html\{[^}]*-webkit-text-size-adjust:100%;/);
    expect(styles).toMatch(/html\{[^}]*text-size-adjust:100%;/);
  });
});
