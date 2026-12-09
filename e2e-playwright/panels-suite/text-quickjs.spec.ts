import { expect, test } from '@grafana/plugin-e2e';

test.use({ openFeature: { flags: { 'grafana.newTextPanel': true } } });

for (const wasm of [true, false]) {
  test(`Text QuickJS with WASM ${wasm ? 'enabled' : 'blocked'}`, async ({ page, gotoDashboardPage }) => {
    await page.route('**/d/**', async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        headers: {
          ...response.headers(),
          'content-security-policy': `script-src 'self' 'unsafe-inline' ${wasm ? "'wasm-unsafe-eval'" : ''}`,
        },
      });
    });
    const dashboard = await gotoDashboardPage({ uid: 'WZ7AhQiVz' });
    const editor = await dashboard.addPanel();
    await editor.setVisualization('Text');
    await expect(page.getByRole('switch', { name: 'Experimental QuickJS templates' })).toHaveCount(0);
    if (!wasm) {
      await expect(page.getByTestId('TextNGEditor-preview')).toContainText('wasm-unsafe-eval');
      return;
    }
    const template = page.getByRole('textbox', { name: 'Template', exact: true });
    const body = page.getByTestId('TextNGEditor-preview').frameLocator('iframe').locator('body');
    await template.fill('{{#if true}}ordinary template{{/if}}');
    await expect(body).toContainText('ordinary template');
    const pickFile = async (name: string) => {
      await page.getByRole('button', { name: 'Edit file' }).click();
      await page.getByRole('menuitemradio', { name, exact: true }).click();
    };
    await pickFile('Before render TS/JS');
    const script = page.getByRole('textbox', { name: 'Before render TS/JS' });
    await script.fill('aasdf');
    const warning = page.getByTestId('data-testid Panel status warning');
    await warning.click();
    await expect(page.getByText(/Before-render script skipped/)).toBeVisible();
    await warning.click();
    await expect(body).toContainText('ordinary template');
    await script.fill('const greeting: string =');
    await expect(page.locator('.cm-lintRange-error')).toBeVisible();
    await expect(script).toBeFocused();
    await expect(body).toContainText('ordinary template');
    await script.pressSequentially(' "blue sky";', { delay: 300 });
    await expect(script).toBeFocused();
    await expect(page.locator('.cm-lintRange-error')).toHaveCount(0);
    await script.fill(
      'const greeting: string = "blue sky"; context.handlebars.registerHelper("hello", () => greeting);'
    );
    await pickFile('Template');
    await template.fill('<b>{{hello}}</b>');
    await expect(body).toContainText('blue sky');
    await pickFile('CSS');
    const css = 'b { padding: calc(${__theme.spacing.gridSize}px * 2); --dashboard-text: ${Text}; }';
    const cssEditor = page.getByRole('textbox', { name: 'CSS', exact: true });
    await cssEditor.fill(css);
    await expect(body.locator('b')).toHaveCSS('padding-top', '16px');
    await expect
      .poll(() => body.locator('b').evaluate((el) => getComputedStyle(el).getPropertyValue('--dashboard-text').trim()))
      .toBe('temp');
    await expect(cssEditor).toHaveText(css);
  });
}
