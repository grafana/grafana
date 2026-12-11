import { type FC, type HTMLAttributes } from 'react';
import type * as React from 'react';

import { type NavModel, type NavModelItem, type PageLayoutType } from '@grafana/data';
import { type PluginPageBackground } from '@grafana/runtime';

import { type ScrollRefElement } from '../NativeScrollbar';

import { type PageContents } from './PageContents';

export interface PageProps extends HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode;
  navId?: string;
  navModel?: NavModel;
  pageNav?: NavModelItem;
  /** Overrides the page label used in the browser tab title. */
  browserTitle?: string;
  /** Determines the background color of the page. Defaults to primary. */
  background?: PluginPageBackground;
  /** Can be used to place info inline with the heading */
  info?: PageInfoItem[];
  /** Can be used to place actions inline with the heading */
  actions?: React.ReactNode;
  onEditTitle?: (newValue: string) => Promise<void>;
  /** Can be used to customize rendering of title */
  renderTitle?: (title: string) => React.ReactNode;
  /** Can be used to customize or customize and set a page sub title */
  subTitle?: React.ReactNode;
  /** Control the page layout. */
  layout?: PageLayoutType;
  /** Can be used to get the scroll container element to access scroll position */
  onSetScrollRef?: (ref: ScrollRefElement) => void;
}

export interface PageInfoItem {
  label: string;
  value: React.ReactNode;
}

export interface PageType extends FC<PageProps> {
  Contents: typeof PageContents;
}
