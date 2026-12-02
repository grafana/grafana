import type { Meta, StoryObj } from '@storybook/react';

import { createDataFrame } from '@grafana/data';

import { data } from '../FlameGraph/testData/dataNestedSet';

import { FlameGraphViewer } from './FlameGraphViewer';

const df = createDataFrame(data);

const meta: Meta<typeof FlameGraphViewer> = {
  title: 'v2/FlameGraphViewer',
  component: FlameGraphViewer,
};

export default meta;

/** The drop-in default: hand it a data frame, get the full experience. The theme comes from context. */
export const Basic: StoryObj<typeof meta> = {
  render: () => (
    <div style={{ height: 600 }}>
      <FlameGraphViewer data={df} />
    </div>
  ),
};

/** The switcher only offers the views the host allows. Here: flame graph and call tree, no top table. */
export const SubsetOfViews: StoryObj<typeof meta> = {
  render: () => (
    <div style={{ height: 600 }}>
      <FlameGraphViewer data={df} views={['flameGraph', 'callTree']} />
    </div>
  ),
};

/** A declarative default layout: split, stacked vertically, call tree over flame graph. */
export const VerticalSplit: StoryObj<typeof meta> = {
  render: () => (
    <div style={{ height: 700 }}>
      <FlameGraphViewer
        data={df}
        defaultLayout={{ mode: 'split', direction: 'vertical', views: ['callTree', 'flameGraph'] }}
      />
    </div>
  ),
};

/** A single view as the default. The host still gets the switcher to change it. */
export const SingleFlameGraph: StoryObj<typeof meta> = {
  render: () => (
    <div style={{ height: 600 }}>
      <FlameGraphViewer data={df} defaultLayout={{ mode: 'single', views: ['flameGraph'] }} />
    </div>
  ),
};
