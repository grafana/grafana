import { createContext, type ReactNode, useContext } from 'react';
import { useLocation } from 'react-router-dom-v5-compat';
import { useAsync } from 'react-use';

import {
  docsLandingPage,
  findDocPage,
  firstRenderablePage,
  isSupportedManifest,
  type Page,
} from '@grafana/plugin-docs-parser';

import { type DocsManifest, getDocsManifest } from '../../api';

import { DOC_PAGE_PARAM } from './utils';

export interface PluginDocsState {
  loading: boolean;
  error?: Error;
  value?: DocsManifest | null;
  /** The manifest's pages, when its schema is one this Grafana can show */
  pages?: Page[];
  /** The page the URL points at, or null when there is no such page or it has no content */
  page: Page | null;
  pathname: string;
  version: string;
  isInstalled: boolean;
}

const PluginDocsContext = createContext<PluginDocsState | undefined>(undefined);

function resolvePage(pages: Page[], doc: string | null): Page | null {
  const candidate = doc ? findDocPage(pages, doc) : docsLandingPage(pages);
  const page = candidate?.file ? candidate : candidate && firstRenderablePage(candidate);

  return page?.content ? page : null;
}

interface Props {
  pluginId: string;
  version: string;
  isInstalled: boolean;
  children: ReactNode;
}

export function PluginDocsProvider({ pluginId, version, isInstalled, children }: Props) {
  const { pathname, search } = useLocation();
  const doc = new URLSearchParams(search).get(DOC_PAGE_PARAM);
  const { value, loading, error } = useAsync(() => getDocsManifest(pluginId, version), [pluginId, version]);

  // useAsync keeps the previous value while a new request loads
  const manifestPages =
    !loading && value?.manifest && isSupportedManifest(value.manifest) ? value.manifest.pages : undefined;
  // like the catalog website, docs without a landing page are not served at all
  const pages = manifestPages && docsLandingPage(manifestPages) ? manifestPages : undefined;
  const page = pages ? resolvePage(pages, doc) : null;

  return (
    <PluginDocsContext.Provider value={{ loading, error, value, pages, page, pathname, version, isInstalled }}>
      {children}
    </PluginDocsContext.Provider>
  );
}

export function usePluginDocs(): PluginDocsState | undefined {
  return useContext(PluginDocsContext);
}
