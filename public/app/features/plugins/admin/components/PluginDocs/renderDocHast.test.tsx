import { useRef } from 'react';
import { render, screen } from 'test/test-utils';

import { type Page, parseMarkdown } from '@grafana/plugin-docs-parser';

import { useHashTargetOpener } from './DocsCollapsible';
import { renderDocHast } from './renderDocHast';

const setup: Page = { title: 'Setup', slug: 'setup', file: 'setup.md' };
const intro: Page = { title: 'Intro', slug: 'guide/intro', file: 'guide/intro.md' };
const landing: Page = { title: 'Overview', slug: 'index', file: 'index.md' };
const pages: Page[] = [landing, setup, { title: 'Guide', slug: 'guide', file: '', children: [intro] }];

const pathname = '/plugins/test-plugin';

function Docs({ markdown, page = landing }: { markdown: string; page?: Page }) {
  const containerRef = useRef<HTMLDivElement>(null);
  useHashTargetOpener(containerRef, page.slug);
  const { hast } = parseMarkdown(markdown, {
    assetBaseUrl: 'https://cdn.example.com/docs',
    file: page.file,
    snippetValues: { pluginName: 'Test', pluginId: 'test-plugin' },
  });

  return <div ref={containerRef}>{renderDocHast(hast, { pages, page, pathname })}</div>;
}

describe('renderDocHast', () => {
  afterEach(() => {
    window.location.hash = '';
  });

  describe('callouts', () => {
    it('renders a callout as a note Alert with a translated title and no duplicate title', () => {
      render(<Docs markdown={'> [!WARNING]\n> Careful here.'} />);

      const callout = screen.getByRole('note');
      expect(callout).toHaveTextContent('Warning');
      expect(callout).toHaveTextContent('Careful here.');
      expect(screen.getAllByText('Warning')).toHaveLength(1);
    });
  });

  describe('links', () => {
    it('links to another doc page with the page and doc params', () => {
      render(<Docs markdown="[Setup](./setup.md)" />);

      expect(screen.getByRole('link', { name: 'Setup' })).toHaveAttribute(
        'href',
        '/plugins/test-plugin?page=documentation&docPage=setup'
      );
    });

    it('keeps the hash of a page link', () => {
      render(<Docs markdown="[Install](./setup.md#install)" />);

      expect(screen.getByRole('link', { name: 'Install' })).toHaveAttribute(
        'href',
        '/plugins/test-plugin?page=documentation&docPage=setup#install'
      );
    });

    it('links to the landing page without a doc param', () => {
      render(<Docs markdown="[Home](./index.md)" page={setup} />);

      expect(screen.getByRole('link', { name: 'Home' })).toHaveAttribute(
        'href',
        '/plugins/test-plugin?page=documentation'
      );
    });

    it('resolves a link to a category page to its first page', () => {
      render(<Docs markdown="[Intro](./guide/intro.md)" />);

      expect(screen.getByRole('link', { name: 'Intro' })).toHaveAttribute(
        'href',
        '/plugins/test-plugin?page=documentation&docPage=guide/intro'
      );
    });

    it('links to an unknown page by path so the tab can show page not found', () => {
      render(<Docs markdown="[Gone](./missing/page.md)" />);

      expect(screen.getByRole('link', { name: 'Gone' })).toHaveAttribute(
        'href',
        '/plugins/test-plugin?page=documentation&docPage=missing/page'
      );
    });

    it('keeps a fragment link as a plain anchor', () => {
      render(<Docs markdown={'[Jump](#target)\n\n## Target'} />);

      const link = screen.getByRole('link', { name: 'Jump' });
      expect(link).toHaveAttribute('href', '#target');
      expect(link).not.toHaveAttribute('target');
    });

    it('opens an external link in a new tab', () => {
      render(<Docs markdown="[Out](https://example.com/a)" />);

      const link = screen.getByRole('link', { name: 'Out' });
      expect(link).toHaveAttribute('href', 'https://example.com/a');
      expect(link).toHaveAttribute('target', '_blank');
    });

    it('sends a root-relative link to grafana.com', () => {
      render(<Docs markdown="[Docs](/docs/grafana/latest/)" />);

      const link = screen.getByRole('link', { name: 'Docs' });
      expect(link).toHaveAttribute('href', 'https://grafana.com/docs/grafana/latest/');
      expect(link).toHaveAttribute('target', '_blank');
    });
  });

  describe('headings', () => {
    it('shifts content headings down one level and keeps their ids', () => {
      render(<Docs markdown={'## Two\n\n### Three\n\n#### Four\n\n##### Five\n\n###### Six'} />);

      const expected: Array<[string, number]> = [
        ['Two', 3],
        ['Three', 4],
        ['Four', 5],
        ['Five', 6],
        ['Six', 6],
      ];
      for (const [name, level] of expected) {
        const heading = screen.getByRole('heading', { name, level });
        expect(heading).toHaveAttribute('id', name.toLowerCase());
      }
    });
  });

  describe('footnotes', () => {
    it('keeps the footnote ids and back-link attributes', () => {
      const { container } = render(<Docs markdown={'Claim[^1]\n\n[^1]: The source.'} />);

      expect(container.querySelector('[id$="fn-1"]')).toBeInTheDocument();
      expect(container.querySelector('[id$="fnref-1"]')).toBeInTheDocument();
      expect(container.querySelector('[data-footnote-backref]')).toBeInTheDocument();
    });
  });

  describe('collapsibles', () => {
    const markdown = '<details>\n<summary>More</summary>\n\n## Hidden heading\n\nBody\n\n</details>';

    it('renders a native closed details element', () => {
      const { container } = render(<Docs markdown={markdown} />);

      expect(container.querySelector('details')).not.toHaveAttribute('open');
    });

    it('opens the details that contain the hash target', () => {
      window.location.hash = '#hidden-heading';
      const { container } = render(<Docs markdown={markdown} />);

      expect(container.querySelector('details')).toHaveAttribute('open');
    });

    it('opens the details on hashchange', () => {
      const { container } = render(<Docs markdown={markdown} />);
      expect(container.querySelector('details')).not.toHaveAttribute('open');

      window.location.hash = '#hidden-heading';
      window.dispatchEvent(new HashChangeEvent('hashchange'));

      expect(container.querySelector('details')).toHaveAttribute('open');
    });

    it('ignores a hash that cannot be decoded', () => {
      window.location.hash = '#%E0%A4%A';
      const { container } = render(<Docs markdown={markdown} />);

      expect(container.querySelector('details')).not.toHaveAttribute('open');
    });
  });

  describe('other elements', () => {
    it('lazy loads images and defaults the alt text to empty', () => {
      const { container } = render(<Docs markdown="![](./img/a.png)" />);

      const img = container.querySelector('img');
      expect(img).toHaveAttribute('loading', 'lazy');
      expect(img).toHaveAttribute('decoding', 'async');
      expect(img).toHaveAttribute('alt', '');
      expect(img?.getAttribute('src')).toMatch(/^https:\/\/cdn\.example\.com\/docs\//);
    });

    it('loads root-relative images and videos from grafana.com instead of the current Grafana', () => {
      const { container } = render(<Docs markdown={'![](/logout)\n\n![demo](/media/demo.mp4)'} />);

      expect(container.querySelector('img')).toHaveAttribute('src', 'https://grafana.com/logout');
      expect(container.querySelector('video')).toHaveAttribute('src', 'https://grafana.com/media/demo.mp4');
    });

    it('wraps tables in a focusable scroll container', () => {
      const { container } = render(<Docs markdown={'| A | B |\n| - | - |\n| 1 | 2 |'} />);

      const table = container.querySelector('table');
      expect(table?.parentElement).toHaveAttribute('tabindex', '0');
    });

    it('keeps the column alignment as an inline style so it wins over the left-aligned header style', () => {
      const { container } = render(<Docs markdown={'| L | C | R |\n| :- | :-: | -: |\n| 1 | 2 | 3 |'} />);

      const alignments = [...container.querySelectorAll('th, td')].map((cell) => (cell as HTMLElement).style.textAlign);
      expect(alignments).toEqual(['left', 'center', 'right', 'left', 'center', 'right']);
    });

    it('renders task list items as disabled checkboxes in a task list', () => {
      const { container } = render(<Docs markdown={'- [x] Done\n- [ ] Open'} />);

      expect(container.querySelector('ul')).toHaveClass('contains-task-list');
      const boxes = screen.getAllByRole('checkbox');
      expect(boxes).toHaveLength(2);
      expect(boxes[0]).toBeChecked();
      expect(boxes[1]).not.toBeChecked();
      boxes.forEach((box) => expect(box).toBeDisabled());
    });

    it('adds a copy button to code blocks and keeps the highlight classes', () => {
      const { container } = render(<Docs markdown={'```js\nconst a = 1;\n```'} />);

      expect(screen.getByRole('button', { name: 'Copy code' })).toBeInTheDocument();
      expect(container.querySelector('pre code.language-js')).toBeInTheDocument();
      expect(container.querySelector('.hljs-keyword')).toBeInTheDocument();
    });

    it('shows a click-to-play YouTube facade that swaps to an iframe', async () => {
      const { user } = render(<Docs markdown="[Intro video](https://www.youtube.com/watch?v=dQw4w9WgXcQ)" />);

      const play = screen.getByRole('button', { name: 'Play video: Intro video' });
      expect(play.querySelector('img')).toHaveAttribute('src', 'https://i.ytimg.com/vi/dQw4w9WgXcQ/hqdefault.jpg');

      await user.click(play);

      const iframe = screen.getByTitle('Intro video');
      expect(iframe).toHaveAttribute('src', 'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1&rel=0');
    });
  });
});
