# llms.txt files for the Storybook build

`pnpm storybook:build` writes these files into `dist/storybook` after the Storybook build ends. They follow the [llms.txt format](https://llmstxt.org) so AI tools can read the component docs without scraping the site.

- `llms.txt` lists every guide and component as a link with a short description.
- `llms-full.txt` holds the full text of every page in one file.
- `llms/<id>.md` is one markdown page per component or guide: import line, props table and example code.

## How it works

Storybook writes `manifests/components.json` and `manifests/docs.json` when `features.componentsManifest` is on in `main.ts`. The script in this folder reads those two files and `index.json`, and writes the files above. It does not need a running Storybook.

Run `pnpm storybook:llms` to generate the files again from an existing build without building Storybook a second time.

The build fails if a manifest is missing or has a different shape than expected. Storybook marks the manifest format as unstable, so check this script first after you upgrade Storybook.

## Links

Links are relative to `llms.txt` by default. To write absolute links, set `STORYBOOK_LLMS_BASE_URL`, for example `STORYBOOK_LLMS_BASE_URL=https://example.test/ui/latest pnpm storybook:build`.

## What the pages leave out

- Components with no description in the source get no description text. The manifest sometimes holds only a link to the hosted docs, and the script skips those.
- A prop type that lists more than 12 values shows the first 12 and the number left out.
- Absolute file paths in prop types are replaced with the package name.
- Only the guides in `docs.json` appear. At the time of writing that file holds the 5 standalone MDX pages, not the MDX pages attached to a component.

## Tests

Tests sit next to the code and use a trimmed copy of a real build in `__fixtures__`. Run them from the repository root with `pnpm exec jest --no-watch packages/grafana-ui/.storybook/llms`.
