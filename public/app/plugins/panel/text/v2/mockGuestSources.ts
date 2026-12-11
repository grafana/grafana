jest.mock(
  'handlebars/dist/handlebars.min.js?guest-source',
  () => ({
    __esModule: true,
    default: jest.requireActual('fs').readFileSync(require.resolve('handlebars/dist/handlebars.min.js'), 'utf8'),
  }),
  { virtual: true }
);

jest.mock(
  './guestEntry.js?text-panel-runtime',
  () => ({
    __esModule: true,
    default: jest
      .requireActual('child_process')
      .execFileSync(
        require.resolve('esbuild/bin/esbuild'),
        [require.resolve('./guestEntry.js'), '--bundle', '--format=iife', '--target=es2020'],
        { encoding: 'utf8' }
      ),
  }),
  { virtual: true }
);
