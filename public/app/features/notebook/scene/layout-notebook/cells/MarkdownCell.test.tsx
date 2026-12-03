import { fireEvent, render, screen, waitFor } from 'test/test-utils';

import { config, locationService } from '@grafana/runtime';
import { type CellContentKind } from 'app/features/notebook/types';

import { MarkdownCell, resetInitialHashRestorationForTests } from './MarkdownCell';
import { HEADING_ID_PREFIX } from './markdownHeadingAnchors';

jest.mock('@grafana/ui/internal', () => {
  const { useEffect, useRef } = require('react');

  return {
    ...jest.requireActual('@grafana/ui/internal'),
    InternalCodeMirrorEditor: ({
      value,
      basicSetup,
      extensions,
      onChange,
      'aria-label': ariaLabel,
    }: {
      value: string;
      basicSetup?: { history?: boolean };
      extensions?: unknown[];
      onChange: (value: string) => void;
      'aria-label'?: string;
    }) => {
      const ref = useRef(null);

      useEffect(() => {
        // Baseline is 3 now (livePreview + the permanent scrollMarginExtension + the Enter/Shift-Enter
        // keymap) — a real focus grant adds exactly one more on top of that.
        if (!extensions || extensions.length < 4) {
          return;
        }

        const frame = requestAnimationFrame(() => ref.current?.focus());
        return () => cancelAnimationFrame(frame);
      }, [extensions]);

      return (
        <textarea
          ref={ref}
          aria-label={ariaLabel}
          value={value}
          data-native-history={basicSetup?.history === false ? 'disabled' : 'enabled'}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    },
  };
});

const content: CellContentKind = { kind: 'Markdown', spec: { text: '**bold**' } };

const waitForFrame = () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));

describe('MarkdownCell', () => {
  it('renders nothing for a non-Markdown content kind', () => {
    const other: CellContentKind = { kind: 'Code', spec: { code: 'select 1', language: 'sql' } };
    const { container } = render(<MarkdownCell content={other} isEditing={false} onChange={jest.fn()} />);

    expect(container).toBeEmptyDOMElement();
  });

  it('renders sanitized markdown while the notebook is being read', async () => {
    render(<MarkdownCell content={content} isEditing={false} onChange={jest.fn()} />);

    expect(await screen.findByText('bold')).toBeInTheDocument();
    expect(screen.queryByLabelText('Markdown')).not.toBeInTheDocument();
  });

  it.each([
    { name: 'a paragraph', prefix: '' },
    { name: 'a list item', prefix: '- ' },
  ])('allows long inline code in $name to wrap, including unbroken identifiers', async ({ prefix }) => {
    const identifier = 'notebook_record_fingerprint_'.repeat(12);
    const markdown: CellContentKind = { kind: 'Markdown', spec: { text: `${prefix}\`${identifier}\`` } };
    render(<MarkdownCell content={markdown} isEditing={false} onChange={jest.fn()} />);

    expect(await screen.findByText(identifier, { selector: 'code' })).toHaveStyle({
      whiteSpace: 'normal',
      overflowWrap: 'anywhere',
    });
  });

  it('keeps fenced code whitespace intact and its container scrollable', async () => {
    const markdown: CellContentKind = {
      kind: 'Markdown',
      spec: { text: '```\nfirst   column\n    indented line\n```' },
    };
    render(<MarkdownCell content={markdown} isEditing={false} onChange={jest.fn()} />);

    const code = await screen.findByText(/first.*column/, { selector: 'pre code' });
    expect(code.textContent).toBe('first   column\n    indented line\n');
    expect(code.parentElement).toHaveStyle({ overflow: 'auto' });
    expect(code).not.toHaveStyle({ whiteSpace: 'normal' });
  });

  it('offers an editor once the notebook is being edited, instead of the static render', async () => {
    render(<MarkdownCell content={content} isEditing={true} onChange={jest.fn()} />);

    expect(await screen.findByLabelText('Markdown')).toBeInTheDocument();
    expect(screen.queryByText('bold')).not.toBeInTheDocument();
  });

  describe('contents links', () => {
    const withContents: CellContentKind = {
      kind: 'Markdown',
      spec: { text: '## Table of Contents\n\n- [Herbs](#herbs)\n\n## Herbs\n\nBasil.' },
    };

    afterEach(() => {
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
      resetInitialHashRestorationForTests();
    });

    it('gives headings ids so a contents link has somewhere to go', async () => {
      const { rerender } = render(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      expect(await screen.findByRole('heading', { name: 'Herbs' })).toHaveAttribute('id', `${HEADING_ID_PREFIX}herbs`);

      const updated: CellContentKind = {
        kind: 'Markdown',
        spec: { text: '## Spices\n\nCumin.' },
      };
      rerender(<MarkdownCell content={updated} isEditing={false} onChange={jest.fn()} />);

      expect(await screen.findByRole('heading', { name: 'Spices' })).toHaveAttribute(
        'id',
        `${HEADING_ID_PREFIX}spices`
      );
    });

    it('scrolls smoothly to the heading a contents link names', async () => {
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      render(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      fireEvent.click(await screen.findByRole('link', { name: 'Herbs' }));

      expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' });
      expect(locationService.getLocation().hash).toBe('#herbs');
      scrollIntoView.mockRestore();
    });

    it('opens a copied url at the section its fragment names', async () => {
      window.location.hash = '#herbs';
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      render(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      await screen.findByRole('heading', { name: 'Herbs' });
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalledWith({ block: 'start' }));
      scrollIntoView.mockRestore();
    });

    it('does not re-restore hash scroll when editing ends or another cell mounts later', async () => {
      window.location.hash = '#herbs';
      locationService.push({ pathname: '/notebooks/nb1', hash: '#herbs' });
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      const { rerender } = render(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      await screen.findByRole('heading', { name: 'Herbs' });
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalledTimes(1));

      // Enter and exit edit mode
      rerender(<MarkdownCell content={withContents} isEditing={true} onChange={jest.fn()} />);
      rerender(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      // Mount another cell while the hash is still present in the URL
      const otherCell: CellContentKind = {
        kind: 'Markdown',
        spec: { text: '## Other Heading\n\nContent.' },
      };
      render(<MarkdownCell content={otherCell} isEditing={false} onChange={jest.fn()} />);
      await screen.findByRole('heading', { name: 'Other Heading' });

      // Should not have jumped to #herbs again
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      scrollIntoView.mockRestore();
    });

    it('restores fragment on a new notebook when navigating client-side from an unhashed notebook', async () => {
      // First notebook without any fragment
      locationService.push({ pathname: '/notebooks/nb-plain', hash: '' });
      window.location.hash = '';
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      const { unmount } = render(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      await screen.findByRole('heading', { name: 'Herbs' });
      expect(scrollIntoView).not.toHaveBeenCalled();
      unmount();

      // Client-side open of another notebook with a section fragment
      window.location.hash = '#other-heading';
      locationService.push({ pathname: '/notebooks/nb-hashed', hash: '#other-heading' });

      const notebook2Cell: CellContentKind = {
        kind: 'Markdown',
        spec: { text: '## Other Heading\n\nContent.' },
      };
      render(<MarkdownCell content={notebook2Cell} isEditing={false} onChange={jest.fn()} />);

      await screen.findByRole('heading', { name: 'Other Heading' });
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalledTimes(1));
      expect(scrollIntoView).toHaveBeenCalledWith({ block: 'start' });
      scrollIntoView.mockRestore();
    });

    it('does not jump or steal scroll on remount/uncollapse after a ToC link click sets the hash', async () => {
      // Open notebook with no hash initially
      locationService.push({ pathname: '/notebooks/nb1', hash: '' });
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      const { rerender } = render(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      await screen.findByRole('heading', { name: 'Herbs' });
      expect(scrollIntoView).not.toHaveBeenCalled();

      // Click Table of Contents link
      fireEvent.click(await screen.findByRole('link', { name: 'Herbs' }));
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' });
      expect(locationService.getLocation().hash).toBe('#herbs');

      // Now enter edit mode and leave edit mode; or mount another cell
      rerender(<MarkdownCell content={withContents} isEditing={true} onChange={jest.fn()} />);
      rerender(<MarkdownCell content={withContents} isEditing={false} onChange={jest.fn()} />);

      const otherCell: CellContentKind = {
        kind: 'Markdown',
        spec: { text: '## Other Heading\n\nContent.' },
      };
      render(<MarkdownCell content={otherCell} isEditing={false} onChange={jest.fn()} />);
      await screen.findByRole('heading', { name: 'Other Heading' });

      // No additional scrollIntoView calls should have occurred
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      scrollIntoView.mockRestore();
    });

    it('leaves a link whose heading is not on the page to the browser', async () => {
      const markdown: CellContentKind = { kind: 'Markdown', spec: { text: '[Missing](#missing)' } };
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      render(<MarkdownCell content={markdown} isEditing={false} onChange={jest.fn()} />);

      const click = fireEvent.click(await screen.findByRole('link', { name: 'Missing' }));

      expect(click).toBe(true);
      expect(scrollIntoView).not.toHaveBeenCalled();
      scrollIntoView.mockRestore();
    });

    it('does not throw on a fragment that is not valid percent-encoding', async () => {
      const markdown: CellContentKind = { kind: 'Markdown', spec: { text: '[Broken](#%)' } };
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      render(<MarkdownCell content={markdown} isEditing={false} onChange={jest.fn()} />);

      expect(() => fireEvent.click(screen.getByRole('link', { name: 'Broken' }))).not.toThrow();
      expect(scrollIntoView).not.toHaveBeenCalled();
      scrollIntoView.mockRestore();
    });

    it('leaves external links, suffix-matching paths, and links with different query params to the browser', async () => {
      const markdown: CellContentKind = {
        kind: 'Markdown',
        spec: {
          text: [
            '[External](https://example.com/notebooks/nb1#herbs)',
            '[Other route](/other-app/notebooks/nb1#herbs)',
            '[Different query](/notebooks/nb1?from=now-6h#herbs)',
            '## Herbs',
          ].join('\n\n'),
        },
      };
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      const { container } = render(<MarkdownCell content={markdown} isEditing={false} onChange={jest.fn()} />, {
        historyOptions: { initialEntries: ['/notebooks/nb1?from=now-1h'] },
      });

      let handledByComponent: boolean | undefined;
      const stopJsdomNavigation = (e: Event) => {
        handledByComponent = e.defaultPrevented;
        e.preventDefault();
      };
      container.addEventListener('click', stopJsdomNavigation);

      try {
        for (const [name, expectedHref] of [
          ['External', 'https://example.com/notebooks/nb1#herbs'],
          ['Other route', '/other-app/notebooks/nb1#herbs'],
          ['Different query', '/notebooks/nb1?from=now-6h#herbs'],
        ]) {
          handledByComponent = undefined;
          const link = await screen.findByRole('link', { name });
          expect(link).toHaveAttribute('href', expectedHref);
          fireEvent.click(link);
          expect(handledByComponent).toBe(false);
        }
      } finally {
        container.removeEventListener('click', stopJsdomNavigation);
      }

      expect(scrollIntoView).not.toHaveBeenCalled();
      expect(locationService.getLocation().hash).toBe('');
      scrollIntoView.mockRestore();
    });

    it('scrolls smoothly when the link matches the current notebook under appSubUrl and search', async () => {
      const originalAppSubUrl = config.appSubUrl;
      config.appSubUrl = '/grafana';
      const markdown: CellContentKind = {
        kind: 'Markdown',
        spec: { text: '[Herbs](/grafana/notebooks/nb1?from=now-1h#herbs)\n\n## Herbs' },
      };
      const scrollIntoView = jest.spyOn(HTMLElement.prototype, 'scrollIntoView');
      try {
        render(<MarkdownCell content={markdown} isEditing={false} onChange={jest.fn()} />, {
          historyOptions: { initialEntries: ['/notebooks/nb1?from=now-1h'] },
        });

        const click = fireEvent.click(await screen.findByRole('link', { name: 'Herbs' }));

        expect(click).toBe(false);
        expect(scrollIntoView).toHaveBeenCalledWith({ behavior: 'smooth', block: 'start' });
        expect(locationService.getLocation().hash).toBe('#herbs');
      } finally {
        config.appSubUrl = originalAppSubUrl;
        scrollIntoView.mockRestore();
      }
    });
  });

  describe('the caret', () => {
    it('is left alone unless the cell was just inserted', async () => {
      render(<MarkdownCell content={content} isEditing={true} onChange={jest.fn()} />);

      const editor = await screen.findByLabelText('Markdown');
      await waitForFrame();
      expect(editor).not.toHaveFocus();
    });

    it('goes to the editor when the cell was just inserted', async () => {
      render(<MarkdownCell content={content} isEditing={true} autoFocus onChange={jest.fn()} />);

      await waitFor(() => expect(screen.getByLabelText('Markdown')).toHaveFocus());
    });

    it('is left alone while the notebook is being read', async () => {
      render(<MarkdownCell content={content} isEditing={false} autoFocus onChange={jest.fn()} />);

      await waitForFrame();
      expect(screen.queryByLabelText('Markdown')).not.toBeInTheDocument();
    });

    it('is not asked for again when edit mode comes back', async () => {
      const { rerender } = render(<MarkdownCell content={content} isEditing={true} autoFocus onChange={jest.fn()} />);
      await waitFor(() => expect(screen.getByLabelText('Markdown')).toHaveFocus());

      rerender(<MarkdownCell content={content} isEditing={false} autoFocus onChange={jest.fn()} />);
      rerender(<MarkdownCell content={content} isEditing={true} autoFocus onChange={jest.fn()} />);

      const editor = await screen.findByLabelText('Markdown');
      await waitForFrame();
      expect(editor).not.toHaveFocus();
    });

    it('is focused again when a fresh request names it, even though it was already the target', async () => {
      const { rerender } = render(
        <MarkdownCell content={content} isEditing={true} autoFocus focusRequestId={1} onChange={jest.fn()} />
      );
      await waitFor(() => expect(screen.getByLabelText('Markdown')).toHaveFocus());

      screen.getByLabelText('Markdown').blur();
      rerender(<MarkdownCell content={content} isEditing={true} autoFocus focusRequestId={2} onChange={jest.fn()} />);

      await waitFor(() => expect(screen.getByLabelText('Markdown')).toHaveFocus());
    });
  });
});
