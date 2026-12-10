import { test, expect } from '@grafana/plugin-e2e';

// With MT plugins the app plugin metas come from an API that needs a session; the page canvas also loads them.
test.use({ openFeature: { flags: { 'plugins.useMTPlugins': true, 'grafana.assistantPageCanvas': true } } });

test('login page does not request the app plugin metas', { tag: ['@login'] }, async ({ selectors, page }) => {
  const metasRequests: string[] = [];
  page.on('request', (request) => {
    if (/\/apis\/plugins\.grafana\.app\/[^/]+\/namespaces\/[^/]+\/metas/.test(request.url())) {
      metasRequests.push(request.url());
    }
  });

  await page.goto(selectors.pages.Login.url);
  await expect(page.getByTestId(selectors.pages.Login.username)).toBeVisible();

  expect(metasRequests).toEqual([]);
});
