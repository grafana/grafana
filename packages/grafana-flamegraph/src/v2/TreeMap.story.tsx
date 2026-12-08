import type { Meta, StoryObj } from '@storybook/react';

import { createDataFrame } from '@grafana/data';

import { data } from '../FlameGraph/testData/dataNestedSet';

import { TreeMap } from './TreeMap';
import { useProfile } from './core/profile';

const df = createDataFrame(data);

const meta: Meta<typeof TreeMap> = {
  title: 'v2/TreeMap',
  component: TreeMap,
};

export default meta;

function TreeMapDemo() {
  const profile = useProfile(df);
  return <div style={{ height: 600 }}>{profile ? <TreeMap profile={profile} /> : null}</div>;
}

/** Click a cell to drill into it; use the breadcrumb to navigate back up. Colors, fonts and the color-scheme control match the flame graph. */
export const Basic: StoryObj<typeof meta> = {
  render: () => <TreeMapDemo />,
};
