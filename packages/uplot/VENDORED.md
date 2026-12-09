# uPlot

This workspace replaces the npm package for local tests of an unreleased [uPlot](https://github.com/leeoniya/uPlot) build.
The patch does not include the build.

From the Grafana root, copy the build from the adjacent uPlot checkout:

```sh
mkdir -p packages/uplot/dist
cp -R ../uplot/dist/. packages/uplot/dist/
```

Run `pnpm install --frozen-lockfile` after you apply the patch.
For each new build, repeat the copy command.
