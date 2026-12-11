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
    await page.getByRole('button', { name: /^Text mode:/ }).click();
    await page.getByRole('menuitemradio', { name: 'HTML', exact: true }).click();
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
    await pickFile('Template');
    await template.fill(
      '<button data-action="show" aria-controls="details">Show {{hello}}</button><div data-ref="details" hidden>Account details</div>'
    );
    await pickFile('After render TS/JS');
    const after = page.getByRole('textbox', { name: 'After render TS/JS' });
    await after.fill(`
      const button = context.element.querySelector('button[data-action="show"]');
      const details = context.element.querySelector('[data-ref="details"]');
      const greeting = context.handlebars.helpers.hello();
      button.addEventListener('click', () => { if (greeting === 'blue sky') details.hidden = !details.hidden; });
    `);
    const button = body.getByRole('button', { name: 'Show blue sky' });
    await expect(button).toHaveAttribute('aria-expanded', 'false');
    await button.focus();
    await button.press('Enter');
    await expect(body.getByText('Account details')).toBeVisible();
    await expect(button).toHaveAttribute('aria-expanded', 'true');
    await button.press('Space');
    await expect(body.getByText('Account details')).toBeHidden();
    await expect(button).toBeFocused();
    await after.fill('throw Error("broken hook")');
    await warning.click();
    await expect(page.getByText(/After-render script failed/)).toBeVisible();
    await expect(button).toBeVisible();
  });
}

test('Account search filters the selected rows before paging and keeps keyboard focus', async ({
  gotoDashboardPage,
}) => {
  const dashboard = await gotoDashboardPage({ uid: 'adssfc8', queryParams: new URLSearchParams({ viewPanel: '16' }) });
  const panel = dashboard.getPanelByTitle('Account search');
  const frame = panel.locator.frameLocator('iframe');
  const search = frame.getByRole('textbox', { name: 'Find an account' });
  const pageInput = frame.getByRole('textbox', { name: 'Page', exact: true });
  const results = frame.locator('[data-ref="results"]');
  await expect(results).toContainText('5 matches · Page 1 of 3');
  await pageInput.fill('2');
  await expect(results).toContainText('Wei Zhang');
  await search.fill('johnson');
  await expect(results).toContainText('Jessica Johnson');
  await expect(pageInput).toHaveValue('1');
  await expect(search).toBeFocused();
  await search.fill('no-such-account');
  await expect(results).toHaveText('No matching accounts');
  await search.fill('');
  await expect(results).toContainText('5 matches · Page 1 of 3');
});
