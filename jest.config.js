// We set this specifically for 2 reasons.
// 1. It makes sense for both CI tests and local tests to behave the same so issues are found earlier
// 2. Any wrong timezone handling could be hidden if we use UTC/GMT local time (which would happen in CI).
process.env.TZ = 'Pacific/Easter'; // UTC-06:00 or UTC-05:00 depending on daylight savings

const esModules = [
  '@faker-js/faker',
  '@wojtekmaj/date-utils',
  'ol',
  '@grafana/viz-renderer',
  'echarts',
  'zrender',
  'd3',
  'd3-color',
  'd3-interpolate',
  'delaunator',
  'get-user-locale',
  'internmap',
  'is-any-array',
  'robust-predicates',
  'leven',
  'nanoid',
  'marked',
  'memoize',
  'memoize-one',
  'mimic-function',
  'ml-regression-polynomial',
  'monaco-promql',
  'react-calendar',
  '@kusto/monaco-kusto',
  'monaco-editor',
  '@msagl',
  'lodash-es',
  'vscode-languageserver-types',
  '@bsull/augurs',
  '@grafana/react-data-grid',
  '@grafana/llm',
  '@grafana/prometheus',
  '@grafana/plugin-ui',
  'pkce-challenge',
  'quickselect',
  'rbush',
  'earcut',
  'pbf',
  'geotiff',
  'uuid',
  '@react-hookz/web',
  '@ver0/deep-equal',
  '@marcbachmann/cel-js',
  'yaml',
  // ESM-only dependencies of @grafana/plugin-docs-parser and hast-util-to-jsx-runtime
  '@grafana/plugin-docs-parser',
  'bail',
  'ccount',
  'collapse-white-space',
  'comma-separated-tokens',
  'decode-named-character-reference',
  'devlop',
  'entities',
  'escape-string-regexp',
  'estree-util-is-identifier-name',
  'hast-util-embedded',
  'hast-util-from-parse5',
  'hast-util-has-property',
  'hast-util-is-body-ok-link',
  'hast-util-is-element',
  'hast-util-minify-whitespace',
  'hast-util-parse-selector',
  'hast-util-phrasing',
  'hast-util-raw',
  'hast-util-sanitize',
  'hast-util-to-jsx-runtime',
  'hast-util-to-mdast',
  'hast-util-to-parse5',
  'hast-util-to-text',
  'hast-util-whitespace',
  'hastscript',
  'html-void-elements',
  'is-plain-obj',
  'longest-streak',
  'lowlight',
  'markdown-table',
  'mdast-util-find-and-replace',
  'mdast-util-from-markdown',
  'mdast-util-gfm',
  'mdast-util-phrasing',
  'mdast-util-to-hast',
  'mdast-util-to-markdown',
  'mdast-util-to-string',
  'micromark',
  'parse5',
  'property-information',
  'rehype-highlight',
  'rehype-minify-whitespace',
  'rehype-sanitize',
  'remark-gfm',
  'remark-parse',
  'remark-rehype',
  'space-separated-tokens',
  'trim-lines',
  'trim-trailing-lines',
  'trough',
  'unified',
  'unist-util-is',
  'unist-util-position',
  'unist-util-stringify-position',
  'unist-util-visit',
  'unist-util-visit-parents',
  'vfile',
  'web-namespaces',
  'zwitch',
].join('|');

// Keep these options in line with createSwcRule in scripts/rspack/rspack.common.ts so tests
// compile code the same way as the production build (for example, swc's default
// useDefineForClassFields: true, which tsconfig's es2018 target would otherwise turn off).
function swcTransform(parser) {
  return [
    require.resolve('@swc/jest'),
    {
      jsc: {
        parser,
        transform: { react: { runtime: 'automatic' } },
      },
    },
  ];
}

module.exports = {
  verbose: false,
  // Recycle a worker once it exceeds this cap so heap growth over a run (most acute during
  // coverage) can't accumulate unbounded. Applies even at --maxWorkers=1, where Jest restarts
  // the single worker between test files. Per-worker cap, not a reservation; tune via --logHeapUsage.
  workerIdleMemoryLimit: '1GB',
  testEnvironment: 'jsdom',
  testEnvironmentOptions: {
    customExportConditions: ['@grafana-app/source', 'browser'],
  },
  transform: {
    '^.+\\.ts$': swcTransform({ syntax: 'typescript' }),
    '^.+\\.tsx$': swcTransform({ syntax: 'typescript', tsx: true }),
    '^.+\\.(js|jsx|mjs)$': swcTransform({ syntax: 'ecmascript', jsx: true }),
  },
  transformIgnorePatterns: [
    // Transform listed ESM packages at the top level or nested under another package
    // (e.g. @grafana/plugin-ui → uuid). Top-level still uses prefix matching so
    // entries like `d3` continue to cover related packages (d3-force, etc.).
    // pnpm stores packages in node_modules/.pnpm/<name>@<version>/node_modules/<name>, so the
    // `.pnpm` segment is skipped and the inner node_modules segment decides.
    `/node_modules/(?!\\.pnpm/|(?:${esModules})|(?:.*/(?:${esModules})/))`,
  ],
  moduleDirectories: ['public', 'node_modules'],
  roots: [
    '<rootDir>/public/app',
    '<rootDir>/public/swagger',
    '<rootDir>/public/test',
    '<rootDir>/packages',
    '<rootDir>/scripts/tests',
  ],
  testRegex: '(\\.|/)(test)\\.(jsx?|tsx?)$',
  moduleFileExtensions: ['ts', 'tsx', 'js', 'jsx', 'json', 'cjs'],
  setupFiles: ['jest-canvas-mock', './public/test/jest-setup.ts'],
  testTimeout: 30000,
  resolver: `<rootDir>/public/test/jest-resolver.js`,
  setupFilesAfterEnv: ['./public/test/setupTests.ts'],
  globals: {
    __webpack_public_path__: '', // empty string
  },
  moduleNameMapper: {
    '^@grafana/viz-renderer/runtime$': '<rootDir>/node_modules/@grafana/viz-renderer/echarts/initializeECharts.js',
    '^@grafana/viz-renderer/echarts/defaults$': '<rootDir>/node_modules/@grafana/viz-renderer/echarts/shared.js',
    '\\.(svg|png|jpg)': '<rootDir>/public/test/mocks/images.ts',
    '\\.css': '<rootDir>/public/test/mocks/style.ts',
    '^react-inlinesvg$': '<rootDir>/public/test/mocks/react-inlinesvg.tsx',
    // resolve directly as monaco and kusto don't have main property in package.json which jest needs
    '^monaco-editor$': 'monaco-editor/esm/vs/editor/editor.api.js',
    '@kusto/monaco-kusto': '@kusto/monaco-kusto/release/esm/monaco.contribution.js',
    // near-membrane-dom won't work in a nodejs environment.
    '@locker/near-membrane-dom': '<rootDir>/public/test/mocks/nearMembraneDom.ts',
    // prevent systemjs amd extra from breaking tests.
    'systemjs/dist/extras/amd': '<rootDir>/public/test/mocks/systemjsAMDExtra.ts',
    '@bsull/augurs': '<rootDir>/public/test/mocks/augurs.ts',
    // Mock @grafana/assistant to prevent initialization errors in tests
    '^@grafana/assistant$': '<rootDir>/public/test/mocks/assistant.ts',
    // Mock measureText to prevent invalid calculations with uPlot
    '^@grafana/ui/src/utils/measureText$': '<rootDir>/packages/grafana-ui/src/utils/measureText.ts',
  },
  // Log the test results with dynamic Loki tags. Drone CI only
  reporters: ['default', ['<rootDir>/public/test/log-reporter.js', { enable: process.env.DRONE === 'true' }]],
  watchPlugins: ['jest-watch-typeahead/filename', 'jest-watch-typeahead/testname'],
  testPathIgnorePatterns: [
    '/node_modules/',
    // Decoupled plugins run their own tests so ignoring them here.
    '<rootDir>/public/app/plugins/datasource/grafana-testdata-datasource',
    '<rootDir>/public/app/plugins/datasource/graphite',
  ],
};
