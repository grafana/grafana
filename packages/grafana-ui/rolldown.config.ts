import { createRequire } from 'node:module';
import type { RolldownOptions } from 'rolldown';
import copy from 'rollup-plugin-copy';

import { createPackageConfig } from '../rolldown.config.parts.ts';

const rq = createRequire(import.meta.url);
const icons: string[] = rq('../../public/app/core/icons/cached.json');

const iconSrcPaths = icons.map((iconSubPath) => {
  // eslint-disable-next-line @grafana/no-restricted-img-srcs
  return `../../public/img/icons/${iconSubPath}.svg`;
});

// The `grafana-ui` command runs in Node through `npx`, so it is built on its own and never imports the components.
const binConfig: RolldownOptions = {
  input: { 'grafana-ui': './src/bin/grafana-ui.ts' },
  platform: 'node',
  tsconfig: 'tsconfig.build.json',
  external: [/^node:/],
  onLog(level, log, defaultHandler) {
    defaultHandler(level === 'warn' ? 'error' : level, log);
  },
  output: { format: 'es', dir: 'dist/bin', entryFileNames: '[name].mjs', banner: '#!/usr/bin/env node' },
};

export default [
  ...createPackageConfig({
    // SVG imports are inlined as markup strings.
    moduleTypes: { '.svg': 'text' },
    plugins: [
      copy({
        targets: [{ src: iconSrcPaths, dest: './dist/public/' }],
        flatten: false,
      }),
    ],
  }),
  binConfig,
];
