import { type ExtraProps } from 'hast-util-to-jsx-runtime';
import { type ComponentPropsWithoutRef, type RefObject, useEffect } from 'react';

export function DocsCollapsible({ node, children, ...rest }: ComponentPropsWithoutRef<'details'> & ExtraProps) {
  return <details {...rest}>{children}</details>;
}

// the browser's own hash scroll misses targets inside closed details, so open them first
export function useHashTargetOpener(containerRef: RefObject<HTMLElement | null>, pageSlug: string, routerHash = '') {
  useEffect(() => {
    const openHashTarget = () => {
      let id: string;
      try {
        id = decodeURIComponent(window.location.hash.slice(1));
      } catch {
        return;
      }

      const target = id ? document.getElementById(id) : null;
      if (!target || !containerRef.current?.contains(target)) {
        return;
      }

      for (let el = target.closest('details'); el; el = el.parentElement?.closest('details') ?? null) {
        el.open = true;
      }
      target.scrollIntoView();
    };

    openHashTarget();
    window.addEventListener('hashchange', openHashTarget);
    return () => window.removeEventListener('hashchange', openHashTarget);
  }, [containerRef, pageSlug, routerHash]);
}
