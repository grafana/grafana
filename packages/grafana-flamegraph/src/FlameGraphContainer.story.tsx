import type { Meta, StoryObj } from '@storybook/react';

import { createDataFrame, type DataFrameDTO } from '@grafana/data';
import { useTheme2 } from '@grafana/ui';

import { data } from './FlameGraph/testData/dataNestedSet';
import { spreadMatchesData } from './FlameGraph/testData/dataSpreadMatches';
import FlameGraphContainer, { type Props } from './FlameGraphContainer';

const WrappedFlameGraph = ({ frame = data, ...props }: Omit<Props, 'getTheme'> & { frame?: DataFrameDTO }) => {
  const theme = useTheme2();
  const df = createDataFrame(frame);
  return <FlameGraphContainer {...props} data={df} getTheme={() => theme} />;
};

const meta: Meta<typeof FlameGraphContainer> = {
  title: 'FlameGraphContainer',
  render: (args) => {
    return <WrappedFlameGraph {...args} />;
  },
};

export default meta;
export const Basic: StoryObj<typeof meta> = {};

export const SpreadSearchMatches: StoryObj<typeof meta> = {
  render: (args) => <WrappedFlameGraph {...args} frame={spreadMatchesData} />,
};
