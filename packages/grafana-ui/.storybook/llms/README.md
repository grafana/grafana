# llms.txt files for the Storybook build

`pnpm storybook:build` writes these files into `dist/storybook` after the Storybook build ends. They follow the [llms.txt format](https://llmstxt.org) so AI tools can read the component docs without scraping the site.

- `llms.txt` lists every guide and component as a link with a short description.
- `llms-full.txt` holds the full text of every page in one file.
- `llms/<id>.md` is one markdown page per component or guide: usage guidance, import line, props table and example code.

## How it works

Storybook writes `manifests/components.json` and `manifests/docs.json` when `features.componentsManifest` is on in `main.ts`. The script in this folder reads those two files and `index.json`, and writes the files above. It does not need a running Storybook.

The manifests do not hold the written usage guidance, such as Do's and Don'ts. That text lives in a `.mdx` file next to each component, which the component's story file imports as its docs page. The script finds the story file from the `path` in `components.json`, follows its `.mdx` import, cleans the MDX and adds it as the "Guidance" section of the component page. This is why the script must run from the package folder: it reads the source files as well as the build output. Components with no `.mdx` file get no Guidance section.

The cleaner drops demo components, `<ArgTypes>` (the props table is already there), images and imports. It also drops headings with nothing under them, such as the `### Props` heading that is left behind when `<ArgTypes>` is removed. A heading that only introduces sub-headings stays. It turns HTML tables into markdown tables and keeps the prose, including prose inside `<Stack>` and `<div>` wrappers. If a guidance page looks wrong, run the cleaner on that `.mdx` file first.

Run `pnpm storybook:llms` to generate the files again from an existing build without building Storybook a second time.

The build fails if a manifest is missing or has a different shape than expected. Storybook marks the manifest format as unstable, so check this script first after you upgrade Storybook.

## Deprecated components and props

A component counts as deprecated if its source has a `@deprecated` tag, or if its stories sit in a `Deprecated` folder in the Storybook sidebar. Either signal is enough, because the two do not always match. A deprecated component:

- starts its `llms.txt` description with `Deprecated:` and the replacement note, for example `Deprecated: use Stack component instead.`
- gets a `> **Deprecated:** …` line under the title of its page.

The note comes from the `@deprecated` tag. The script turns `{@link Field}` into `Field` and removes links to the hosted Storybook. A deprecated prop shows `Deprecated: …` in the props table instead of the raw `@deprecated` tag.

## Links between pages

The MDX files link to other components with addresses written for the browser, such as `?path=/docs/inputs-iconbutton--docs` or `/docs/layout-stack--docs`. Those addresses mean nothing outside the running Storybook, so the script rewrites them to the generated page of that component, for example `inputs-iconbutton.md`. A link to one story goes to the page of its component, and an anchor on the link is dropped. A link with no matching page becomes plain text. Links to other sites are left alone.

## Links

Links are relative to `llms.txt` by default. To write absolute links, set `STORYBOOK_LLMS_BASE_URL`, for example `STORYBOOK_LLMS_BASE_URL=https://example.test/ui/latest pnpm storybook:build`.

## What the pages leave out

- The `llms.txt` description of a component comes from the manifest, then from the first paragraph of its guidance. The manifest sometimes holds only a link to the hosted docs, and the script skips those. A component with neither gets no description text.
- A prop type that lists more than 12 values shows the first 12 and the number left out.
- Absolute file paths in prop types are replaced with the package name.
- The guides section holds only the pages in `docs.json`. At the time of writing that is the 5 standalone MDX pages. The MDX files attached to components appear as the Guidance section of the component page instead.
- Live demos and images in the MDX files are not included, because they are not text.

## Tests

Tests sit next to the code and use a trimmed copy of a real build in `__fixtures__`. Run them from the repository root with `pnpm exec jest --no-watch packages/grafana-ui/.storybook/llms`.
