import { css, cx } from '@emotion/css';
import { useCallback, useState } from 'react';
import * as React from 'react';

import { type DataFrame, type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { IconButton, Input, RadioButtonGroup, useStyles2 } from '@grafana/ui';

import { CallTree } from './CallTree';
import { FlameGraph } from './FlameGraph';
import { TopTable } from './TopTable';
import { TreeMap } from './TreeMap';
import { ThemeBridge } from './core/ThemeBridge';
import { useProfileNavigation } from './core/navigation';
import { type Profile, type ProfileOptions, useProfile } from './core/profile';
import {
  type ContextMenuExtension,
  type ProfileInteraction,
  type ProfileLayout,
  type ProfileView,
  type TableNGFlags,
} from './core/types';
import { useDebounce } from './internal/hooks';

export interface FlameGraphViewerProps {
  profile?: Profile;
  data?: DataFrame;
  profileOptions?: ProfileOptions;
  views?: ProfileView[];
  defaultLayout?: ProfileLayout;
  theme?: GrafanaTheme2;
  onInteraction?: (event: ProfileInteraction) => void;
  toolbarExtras?: React.ReactNode;
  contextMenuExtensions?: ContextMenuExtension;
  tableNG?: TableNGFlags;
  fillHeight?: boolean;
  stickyToolbar?: boolean;
  className?: string;
}

const ALL_VIEWS: ProfileView[] = ['flameGraph', 'topTable', 'callTree', 'treeMap'];
const VIEW_LABEL: Record<ProfileView, string> = {
  flameGraph: 'Flame graph',
  topTable: 'Top table',
  callTree: 'Call tree',
  treeMap: 'Tree map',
};
const modeOptions: Array<SelectableValue<'single' | 'split'>> = [
  { value: 'single', label: 'Single' },
  { value: 'split', label: 'Split' },
];

export function FlameGraphViewer(props: FlameGraphViewerProps) {
  const {
    data,
    profileOptions,
    theme,
    onInteraction,
    toolbarExtras,
    contextMenuExtensions,
    tableNG,
    fillHeight,
    stickyToolbar,
    className,
  } = props;
  const views = props.views ?? ALL_VIEWS;
  const styles = useStyles2(getStyles, Boolean(fillHeight), Boolean(stickyToolbar));

  const builtProfile = useProfile(data, profileOptions);
  const profile = props.profile ?? builtProfile;
  const nav = useProfileNavigation(profile);

  const [layout, setLayout] = useState<ProfileLayout>(() => props.defaultLayout ?? initialLayout(views));
  const [localSearch, setLocalSearch] = useSearchInput(nav.search, nav.setSearch);

  const changeLayout = useCallback(
    (next: ProfileLayout) => {
      setLayout(next);
      onInteraction?.({ type: 'layoutChanged', layout: next });
    },
    [onInteraction]
  );

  const setMode = useCallback(
    (mode: 'single' | 'split') => {
      if (mode === 'split') {
        const second = views.find((v) => v !== layout.views[0]) ?? views[0];
        changeLayout({ mode: 'split', direction: layout.direction ?? 'horizontal', views: [layout.views[0], second] });
      } else {
        changeLayout({ mode: 'single', views: [layout.views[0]] });
      }
    },
    [views, layout, changeLayout]
  );

  if (!profile) {
    return null;
  }

  const renderView = (view: ProfileView, key?: string) => {
    switch (view) {
      case 'topTable':
        return (
          <TopTable key={key} profile={profile} navigation={nav} onInteraction={onInteraction} tableNG={tableNG} />
        );
      case 'callTree':
        return (
          <CallTree
            key={key}
            profile={profile}
            navigation={nav}
            onInteraction={onInteraction}
            contextMenuExtensions={contextMenuExtensions}
          />
        );
      case 'treeMap':
        return <TreeMap key={key} profile={profile} navigation={nav} onInteraction={onInteraction} />;
      case 'flameGraph':
      default:
        return (
          <FlameGraph
            key={key}
            profile={profile}
            navigation={nav}
            onInteraction={onInteraction}
            contextMenuExtensions={contextMenuExtensions}
          />
        );
    }
  };

  const viewOptions: Array<SelectableValue<ProfileView>> = views.map((v) => ({ value: v, label: VIEW_LABEL[v] }));
  const showReset = Boolean(nav.search || nav.focus || nav.sandwich);

  const renderPane = (slot: 0 | 1) => {
    const view = layout.views[slot];
    const other = slot === 0 ? layout.views[1] : layout.views[0];
    const onChange = (v: ProfileView) =>
      changeLayout(
        layout.mode === 'single'
          ? { mode: 'single', views: [v] }
          : slot === 0
            ? { ...layout, views: [v, layout.views[1]] }
            : { ...layout, views: [layout.views[0], v] }
      );
    return (
      <div className={styles.pane} key={slot}>
        <div className={cx(styles.paneHeader, slot === 1 && layout.direction !== 'vertical' && styles.paneHeaderEnd)}>
          <RadioButtonGroup
            size="sm"
            options={viewOptions}
            disabledOptions={layout.mode === 'split' ? [other] : []}
            value={view}
            onChange={onChange}
          />
        </div>
        <div className={styles.paneViz}>{renderView(view, String(slot))}</div>
      </div>
    );
  };

  const body =
    layout.mode === 'single' ? (
      renderPane(0)
    ) : (
      <div className={cx(styles.split, layout.direction === 'vertical' ? styles.splitVertical : styles.splitHorizontal)}>
        {renderPane(0)}
        {renderPane(1)}
      </div>
    );

  return (
    <ThemeBridge theme={theme}>
      <div className={cx(styles.container, className)}>
        <div className={styles.toolbar}>
          <div className={styles.leftControls}>
            <div className={styles.search}>
              <Input
                value={localSearch ?? ''}
                placeholder="Search..."
                onChange={(e) => setLocalSearch(e.currentTarget.value)}
              />
            </div>
            {views.length > 1 && (
              <RadioButtonGroup size="sm" options={modeOptions} value={layout.mode} onChange={setMode} />
            )}
          </div>
          <div className={styles.controls}>
            {showReset && (
              <IconButton
                name="history-alt"
                size="sm"
                tooltip="Reset focus, sandwich and search"
                aria-label="Reset"
                onClick={() => {
                  nav.reset();
                  setLocalSearch('');
                }}
              />
            )}
            {toolbarExtras}
          </div>
        </div>
        <div className={styles.body}>{body}</div>
      </div>
    </ThemeBridge>
  );
}

function initialLayout(views: ProfileView[]): ProfileLayout {
  if (views.length >= 2) {
    return { mode: 'split', direction: 'horizontal', views: [views[0], views[1]] };
  }
  return { mode: 'single', views: [views[0]] };
}

function useSearchInput(search: string, setSearch: (s: string) => void): [string, (s: string) => void] {
  const [local, setLocal] = useState(search);
  const [prev, setPrev] = useState(search);

  useDebounce(
    () => {
      setSearch(local);
    },
    250,
    [local]
  );

  if (prev !== search) {
    setPrev(search);
    if (search !== local) {
      setLocal(search);
    }
  }

  return [local, setLocal];
}

function getStyles(theme: GrafanaTheme2, fillHeight: boolean, sticky: boolean) {
  return {
    container: css({
      display: 'flex',
      flexDirection: 'column',
      width: '100%',
      height: '100%',
      minHeight: 0,
      gap: theme.spacing(1),
    }),
    toolbar: css({
      display: 'flex',
      flexWrap: 'wrap',
      alignItems: 'center',
      justifyContent: 'space-between',
      gap: theme.spacing(1),
      ...(sticky
        ? {
            position: 'sticky',
            top: 0,
            zIndex: theme.zIndex.navbarFixed,
            background: theme.colors.background.primary,
          }
        : {}),
    }),
    leftControls: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      flexWrap: 'wrap',
    }),
    search: css({
      flexGrow: 0,
      minWidth: '150px',
      maxWidth: '350px',
    }),
    controls: css({
      display: 'flex',
      alignItems: 'center',
      flexWrap: 'wrap',
      gap: theme.spacing(1),
    }),
    body: css({
      flexGrow: 1,
      minWidth: 0,
      minHeight: 0,
      display: 'flex',
    }),
    split: css({
      flex: '1 1 0',
      minWidth: 0,
      minHeight: 0,
      display: 'flex',
      gap: theme.spacing(1),
    }),
    splitHorizontal: css({
      flexDirection: 'row',
    }),
    splitVertical: css({
      flexDirection: 'column',
    }),
    pane: css({
      flex: '1 1 0',
      minWidth: 0,
      minHeight: 0,
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(0.5),
      ...(fillHeight ? { height: '100%' } : {}),
    }),
    paneHeader: css({
      display: 'flex',
      justifyContent: 'flex-start',
      flexShrink: 0,
    }),
    paneHeaderEnd: css({
      justifyContent: 'flex-end',
    }),
    paneViz: css({
      flex: '1 1 0',
      minWidth: 0,
      minHeight: 0,
      overflow: 'hidden',
    }),
  };
}
