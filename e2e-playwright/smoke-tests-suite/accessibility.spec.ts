import { test, expect } from '@grafana/plugin-e2e';

import { WCAG_AA_TAGS } from '../utils/axe-a11y/tags';

type TestFn = Parameters<typeof test>[2];
type TestOptions = Parameters<TestFn>[0];

interface A11yTestCase {
  url: string;
  /** number of allowed accessibility violations before the test fails. defaults to 0 */
  threshold?: number;
  /** rules to ignore in the running of the test */
  ignoredRules?: string[];
}

test.describe(
  'A11y smokescreen',
  {
    tag: ['@a11y'],
  },
  () => {
    test('/d/n1jR8vnnz/panel-tests-all-panels?editPanel=12', async ({ page, scanForA11yViolations }) => {
      await page.route('https://grafana.com/blog/news.xml', (route) =>
        route.fulfill({
          contentType: 'application/rss+xml',
          headers: { 'access-control-allow-origin': '*' },
          body: `<rss version="2.0"><channel><item>
            <title> </title>
            <link>https://example.com/untitled-news</link>
            <pubDate>Thu, 01 Jan 2026 00:00:00 GMT</pubDate>
            <description>News from a feed with a blank article title.</description>
          </item></channel></rss>`,
        })
      );
      await page.goto('/d/n1jR8vnnz/panel-tests-all-panels?editPanel=12');
      await expect(page.getByRole('link', { name: 'https://example.com/untitled-news', exact: true })).toBeVisible();
      await page.addStyleTag({ content: '*, *::before, *::after { transition: none !important; }' });
      const results = await scanForA11yViolations({
        options: {
          rules: { 'heading-order': { enabled: true } },
          runOnly: { type: 'tag', values: WCAG_AA_TAGS },
        },
      });
      expect(results).toHaveNoA11yViolations();
    });
    (
      [
        // Misc
        { url: '/', ignoredRules: ['target-size'] },
        { url: '/dashboards', ignoredRules: ['label'] },
        { url: '/explore' },
        { url: '/alerting/list', ignoredRules: ['button-name', 'aria-required-parent'] },

        // Dashboard
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge' },
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=2' }, // time series
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=16' }, // stat
        // TODO flaky axe violation
        // { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=18' }, // gauge
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=20' }, // bar gauge
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=24' }, // pie chart
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=22' }, // table
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=14' }, // bar chart
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=26' }, // heatmap
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=34' }, // text
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=8' }, // dashboard list
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=6' }, // alert list
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=10' }, // annotation list
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=28' }, // logs
        { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=4' }, // histogram
        // TODO fix a11y issues
        // { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=41' }, // state timeline
        // { url: '/d/n1jR8vnnz/panel-tests-all-panels?editPanel=62' }, // geomap

        // Dashboard settings
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=settings', ignoredRules: ['target-size'] },
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=versions', ignoredRules: ['target-size'] },
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=permissions', ignoredRules: ['target-size'] },
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=dashboard_json', ignoredRules: ['target-size'] },

        // - Annotations
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=annotations', ignoredRules: ['target-size'] },
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=annotations&editIndex=0', ignoredRules: ['target-size'] },

        // - Variables
        { url: '/d/O6f11TZWk/panel-tests-bar-gauge?editview=variables', ignoredRules: ['target-size'] },
        {
          url: '/d/-Y-tnEDWk/templating-nested-template-variables?editview=variables&editIndex=0',
          ignoredRules: ['target-size'],
        }, // query
        {
          url: '/d/e7c29343-6d1e-4167-9c13-803fe5be8c46/templating-macros?editview=variables&editIndex=0',
          ignoredRules: ['target-size'],
        }, // custom
        {
          url: '/d/spVR9LSMk/templating-textbox-and-data-links?editview=variables&editIndex=0',
          ignoredRules: ['target-size'],
        }, // textbox
        // TODO find dashboards with examples of these variable types
        // { url: '' }, // constant
        // { url: '' }, // datasource
        {
          url: '/d/000000002/datasource-tests-influxdb-templated?editview=variables&editIndex=2',
          ignoredRules: ['target-size'],
        }, // interval
        // TODO find dashboards with examples of these variable types
        // { url: '' }, // filter
        // { url: '' }, // switch

        // - Links
        { url: '/d/yBCC3aKGk/templating-dashboard-links-and-variables?editview=links', ignoredRules: ['target-size'] },
        {
          url: '/d/yBCC3aKGk/templating-dashboard-links-and-variables?editview=links&editIndex=0',
          ignoredRules: ['target-size'],
        }, // Link
        {
          url: '/d/yBCC3aKGk/templating-dashboard-links-and-variables?editview=links&editIndex=1',
          ignoredRules: ['target-size'],
        }, // Dashboard link

        // Connections
        { url: '/connections' },
        { url: '/connections/datasources' },
        { url: '/connections/add-new-connection' },

        // Admin pages
        //  - General
        { url: '/admin/upgrading' },
        { url: '/org' },
        { url: '/admin/settings' },
        { url: '/admin/orgs' },
        { url: '/admin/migrate-to-cloud' },
        { url: '/admin/provisioning', ignoredRules: ['target-size'] },

        // - Plugins
        { url: '/plugins' },
        { url: '/datasources/correlations' },
        { url: '/admin/extensions', ignoredRules: ['button-name'] },

        // - Users and access
        { url: '/admin/users' },
        { url: '/org/teams' },
        { url: '/org/serviceaccounts' },

        { url: '/admin/authentication' },

        // Profile pages
        { url: '/profile' },
        { url: '/profile/notifications' },
        { url: '/profile/password' },
      ] satisfies A11yTestCase[]
    ).forEach(({ url, ...options }) =>
      test(url, async ({ page, selectors, scanForA11yViolations }) => {
        await page.goto(url, { waitUntil: 'domcontentloaded' });
        await expect(page.getByTestId(selectors.components.Breadcrumbs.breadcrumb('Home')).first()).toBeVisible();
        // disable all transitions - this ensures we don't try to test an element mid-transition (e.g. secondary -> primary button will fail contrast)
        await page.addStyleTag({ content: '*, *::before, *::after { transition: none !important; }' });
        await page.waitForTimeout(1_000); // wait an additional second to allow the page to stabilize before starting the scan
        const results = await scanForA11yViolations({
          options: {
            rules: {
              'heading-order': { enabled: true },
            },
            runOnly: {
              type: 'tag',
              values: WCAG_AA_TAGS,
            },
          },
        });
        expect(results).toHaveNoA11yViolations(options);
      })
    );
  }
);
