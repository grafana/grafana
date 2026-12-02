import { css } from '@emotion/css';
import type { Meta, StoryObj } from '@storybook/react';
import { type ReactNode, useState } from 'react';

import { createDataFrame, type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { Button, RadioButtonGroup, useStyles2, useTheme2 } from '@grafana/ui';

import { type CollapsedMap } from '../FlameGraph/dataTransform';
import { data } from '../FlameGraph/testData/dataNestedSet';
import FlameGraphContainer from '../FlameGraphContainer';
import { ColorScheme, type ColorSchemeDiff, type SymbolLabel, type TextAlign } from '../types';

import { FlameGraph } from './FlameGraph';
import { FlameGraphViewer } from './FlameGraphViewer';
import { TopTable } from './TopTable';
import { useProfileNavigation } from './core/navigation';
import { type Profile, useProfile } from './core/profile';
import { type ProfileInteraction } from './core/types';

const df = createDataFrame(data);

const meta: Meta = {
  title: 'v2/Comparison',
  parameters: {
    docs: {
      description: {
        component: 'Before/after of the v1 monolith and the v2 layered API. See flamegraph-v2.md for the full design.',
      },
    },
  },
};

export default meta;

function Panel({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  const styles = useStyles2(getStyles);
  return (
    <section className={styles.panel}>
      <header className={styles.panelHeader}>
        <span className={styles.panelTitle}>{title}</span>
        {note ? <span className={styles.panelNote}>{note}</span> : null}
      </header>
      <div className={styles.panelBody}>{children}</div>
    </section>
  );
}

function V1Monolith() {
  const theme = useTheme2();
  return (
    <Panel title="v1 — <FlameGraph />" note="one component, one prop bag, getTheme required">
      <div style={{ height: 560 }}>
        <FlameGraphContainer data={df} getTheme={() => theme} />
      </div>
    </Panel>
  );
}

function BareFlameGraphDemo() {
  const profile = useProfile(df, { collapsing: false });
  return (
    <Panel title="<FlameGraph controls={false} />" note="was showFlameGraphOnly">
      <div style={{ height: 480 }}>{profile ? <FlameGraph profile={profile} controls={false} /> : null}</div>
    </Panel>
  );
}

function SharedNavDemo() {
  const styles = useStyles2(getStyles);
  const profile = useProfile(df);
  const nav = useProfileNavigation(profile);

  if (!profile) {
    return <div />;
  }

  return (
    <Panel title="useProfile + useProfileNavigation" note="host owns the shell and the shared state">
      <div className={styles.hostToolbar}>
        <input
          className={styles.hostInput}
          placeholder="Host-owned search box…"
          value={nav.search}
          onChange={(e) => nav.setSearch(e.currentTarget.value)}
        />
        <span className={styles.hostState}>
          focus: {nav.focus?.label ?? '—'} · sandwich: {nav.sandwich ?? '—'} · matches: {nav.matches?.size ?? 0}
        </span>
        <button className={styles.hostButton} onClick={() => nav.reset()}>
          Reset
        </button>
      </div>
      <div className={styles.customGrid}>
        <div className={styles.customCell}>
          <TopTable profile={profile} navigation={nav} />
        </div>
        <div className={styles.customCell}>
          <FlameGraph profile={profile} navigation={nav} />
        </div>
      </div>
    </Panel>
  );
}

const colorOptions: Array<SelectableValue<ColorScheme | ColorSchemeDiff>> = [
  { value: ColorScheme.PackageBased, label: 'By package' },
  { value: ColorScheme.ValueBased, label: 'By value' },
];
const alignOptions: Array<SelectableValue<TextAlign>> = [
  { value: 'left', label: 'Left' },
  { value: 'right', label: 'Right' },
];
const symbolOptions: Array<SelectableValue<SymbolLabel>> = [
  { value: 'full', label: 'Full' },
  { value: 'name', label: 'Name' },
];

function HostControlledControlsDemo() {
  const profile = useProfile(df);
  return profile ? <HostControlledControlsInner profile={profile} /> : <div />;
}

function HostControlledControlsInner({ profile }: { profile: Profile }) {
  const styles = useStyles2(getStyles);
  const [colorScheme, setColorScheme] = useState<ColorScheme | ColorSchemeDiff>(ColorScheme.PackageBased);
  const [textAlign, setTextAlign] = useState<TextAlign>('left');
  const [symbolLabel, setSymbolLabel] = useState<SymbolLabel>('full');
  const [collapsed, setCollapsed] = useState<CollapsedMap>(() => profile.getCollapsedMap());

  return (
    <Panel
      title="every control host-owned"
      note="color, alignment, symbol and collapse are driven by this toolbar; the built-in widgets are hidden"
    >
      <div className={styles.hostToolbar}>
        <RadioButtonGroup<ColorScheme | ColorSchemeDiff>
          size="sm"
          options={colorOptions}
          value={colorScheme}
          onChange={setColorScheme}
        />
        <RadioButtonGroup<TextAlign> size="sm" options={alignOptions} value={textAlign} onChange={setTextAlign} />
        <RadioButtonGroup<SymbolLabel> size="sm" options={symbolOptions} value={symbolLabel} onChange={setSymbolLabel} />
        <Button size="sm" variant="secondary" onClick={() => setCollapsed(collapsed.setAllCollapsedStatus(true))}>
          Collapse all
        </Button>
        <Button size="sm" variant="secondary" onClick={() => setCollapsed(collapsed.setAllCollapsedStatus(false))}>
          Expand all
        </Button>
      </div>
      <div style={{ height: 460 }}>
        <FlameGraph
          profile={profile}
          colorScheme={colorScheme}
          onColorSchemeChange={setColorScheme}
          textAlign={textAlign}
          onTextAlignChange={setTextAlign}
          symbolLabel={symbolLabel}
          onSymbolLabelChange={setSymbolLabel}
          collapsed={collapsed}
          onCollapsedChange={setCollapsed}
          controls={{ colorScheme: false, align: false, symbol: false, collapse: false }}
        />
      </div>
    </Panel>
  );
}

function TelemetryDemo() {
  const styles = useStyles2(getStyles);
  const [log, setLog] = useState<ProfileInteraction[]>([]);

  return (
    <Panel title="onInteraction" note="interact with the viewer to see events">
      <div className={styles.telemetryLayout}>
        <div style={{ height: 520 }}>
          <FlameGraphViewer data={df} onInteraction={(event) => setLog((prev) => [event, ...prev].slice(0, 40))} />
        </div>
        <pre className={styles.telemetryLog}>
          {log.length === 0 ? 'No events yet. Search, sort, focus, sandwich, or switch layout.' : null}
          {log.map((event, i) => (
            <div key={i}>{JSON.stringify(event)}</div>
          ))}
        </pre>
      </div>
    </Panel>
  );
}

/**
 * v1: the single exported `FlameGraph` is the whole app. Every knob — layout, which views, telemetry — is a prop on
 * one component, and the theme must be handed in explicitly.
 */
export const Before_V1Monolith: StoryObj = {
  name: 'Before — v1 monolith',
  render: () => <V1Monolith />,
};

/** v2: the same experience from the composed viewer. The name says what it is; the theme comes from context. */
export const After_V2Viewer: StoryObj = {
  name: 'After — v2 viewer',
  render: () => (
    <Panel title="v2 — <FlameGraphViewer />" note="default assembly of the public primitives">
      <div style={{ height: 560 }}>
        <FlameGraphViewer data={df} />
      </div>
    </Panel>
  ),
};

/**
 * v2 beginner: one visualization, no chrome. This replaces v1's `showFlameGraphOnly`, which rendered the whole app
 * and hid the rest. Here one component is mounted directly.
 */
export const BareFlameGraph: StoryObj = {
  name: 'v2 — bare visualization (no chrome)',
  render: () => <BareFlameGraphDemo />,
};

/**
 * v2 advanced: a custom layout the viewer does not offer, with a host-owned toolbar. Search, focus, and sandwich are
 * a plain object (`nav`) shared by both visualizations, so they stay in sync no matter how they are arranged. None of
 * this was reachable in v1, where that state lived inside the monolith.
 */
export const SharedNavigationCustomLayout: StoryObj = {
  name: 'v2 — shared navigation, custom layout',
  render: () => <SharedNavDemo />,
};

/**
 * v2: one typed telemetry channel replaces v1's four `onXxx` callbacks, and reports interactions v1 could not,
 * including color scheme, sandwich, focus, and layout.
 */
export const Telemetry: StoryObj = {
  name: 'v2 — one telemetry channel',
  render: () => <TelemetryDemo />,
};

/**
 * v2 control API: the host drives every flame-graph control (color, alignment, symbol, collapse) from its own
 * toolbar and hides the built-in widgets via `controls`. Value control (the controlled props) and widget
 * visibility (`controls`) are independent axes; the sample-count pill and right-click menu are left in place.
 */
export const HostControlledControls: StoryObj = {
  name: 'v2 — host-controlled controls',
  render: () => <HostControlledControlsDemo />,
};

function getStyles(theme: GrafanaTheme2) {
  return {
    panel: css({
      border: `1px solid ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
      overflow: 'hidden',
    }),
    panelHeader: css({
      display: 'flex',
      alignItems: 'baseline',
      gap: theme.spacing(1),
      padding: theme.spacing(1, 1.5),
      background: theme.colors.background.secondary,
      borderBottom: `1px solid ${theme.colors.border.weak}`,
    }),
    panelTitle: css({
      fontWeight: theme.typography.fontWeightMedium,
      fontFamily: theme.typography.fontFamilyMonospace,
    }),
    panelNote: css({
      color: theme.colors.text.secondary,
      fontSize: theme.typography.bodySmall.fontSize,
    }),
    panelBody: css({
      padding: theme.spacing(1.5),
    }),
    hostToolbar: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1.5),
      marginBottom: theme.spacing(1),
      flexWrap: 'wrap',
    }),
    hostInput: css({
      padding: theme.spacing(0.5, 1),
      borderRadius: theme.shape.radius.default,
      border: `1px solid ${theme.colors.border.medium}`,
      background: theme.colors.background.primary,
      color: theme.colors.text.primary,
      minWidth: '220px',
    }),
    hostState: css({
      color: theme.colors.text.secondary,
      fontFamily: theme.typography.fontFamilyMonospace,
      fontSize: theme.typography.bodySmall.fontSize,
    }),
    hostButton: css({
      padding: theme.spacing(0.5, 1),
      borderRadius: theme.shape.radius.default,
      border: `1px solid ${theme.colors.border.medium}`,
      background: theme.colors.background.primary,
      color: theme.colors.text.primary,
      cursor: 'pointer',
    }),
    customGrid: css({
      display: 'grid',
      gridTemplateColumns: '1fr 1fr',
      gap: theme.spacing(2),
      height: 520,
    }),
    customCell: css({
      minWidth: 0,
      minHeight: 0,
      border: `1px dashed ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
      overflow: 'hidden',
    }),
    telemetryLayout: css({
      display: 'grid',
      gridTemplateColumns: '2fr 1fr',
      gap: theme.spacing(2),
    }),
    telemetryLog: css({
      margin: 0,
      padding: theme.spacing(1),
      background: theme.colors.background.canvas,
      border: `1px solid ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
      fontSize: theme.typography.bodySmall.fontSize,
      overflow: 'auto',
      height: 520,
      whiteSpace: 'pre-wrap',
      wordBreak: 'break-all',
    }),
  };
}
