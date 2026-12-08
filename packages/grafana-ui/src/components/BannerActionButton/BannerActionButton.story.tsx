import { type Meta, type StoryFn } from '@storybook/react';
import { action } from 'storybook/actions';

import { useTheme2 } from '../../themes/ThemeContext';
import { StoryExample } from '../../utils/storybook/StoryExample';
import { hardCodedPalettes } from '../../utils/storybook/hardCodedPalettes';
import { Banner } from '../Banner/Banner';
import { type BannerSeverity } from '../Banner/types';
import { Stack } from '../Layout/Stack/Stack';

import { BannerActionButton } from './BannerActionButton';
import mdx from './BannerActionButton.mdx';

const severities: BannerSeverity[] = ['error', 'warning', 'info', 'success'];

const meta: Meta<typeof BannerActionButton> = {
  title: 'Inputs/BannerActionButton',
  component: BannerActionButton,
  parameters: {
    docs: {
      page: mdx,
    },
  },
  argTypes: {
    severity: { control: 'select', options: [undefined, ...severities] },
    customColor: { control: 'color' },
  },
};

export const Basic: StoryFn<typeof BannerActionButton> = (args) => <BannerActionButton {...args} />;

Basic.args = {
  children: 'Request increase',
  severity: 'warning',
  onClick: action('Action button clicked'),
};

// In the content of a prominent Banner, which gives the button its colors, its label and its hover.
const ProminentExample = ({ severity }: { severity: BannerSeverity }) => (
  <Banner title={`Prominent: ${severity}`} variant={severity} prominent>
    <BannerActionButton onClick={action('Action button clicked')}>Request increase</BannerActionButton>
  </Banner>
);

// In the content of a Banner with the hard-coded palettes from the Banner examples, which fills the button with the
// icon color and labels it with the banner's background.
const CustomColorExample = ({ palette }: { palette: (typeof hardCodedPalettes)[number] }) => {
  const theme = useTheme2();
  const colors = theme.isDark ? palette.dark : palette.light;

  return (
    <Banner title={`Custom: ${palette.name}`} {...colors}>
      <BannerActionButton onClick={action('Action button clicked')}>Request increase</BannerActionButton>
    </Banner>
  );
};

export const Examples: StoryFn<typeof BannerActionButton> = () => (
  <Stack direction="column" gap={3}>
    <StoryExample name="Severities">
      <Stack>
        {severities.map((severity) => (
          <BannerActionButton severity={severity} onClick={action('Action button clicked')} key={severity}>
            {`Severity: ${severity}`}
          </BannerActionButton>
        ))}
      </Stack>
    </StoryExample>
    <StoryExample name="In the content of Banners with the hard-coded palettes">
      <Stack direction="column">
        {hardCodedPalettes.map((palette) => (
          <CustomColorExample palette={palette} key={palette.name} />
        ))}
      </Stack>
    </StoryExample>
    <StoryExample name="In the content of prominent Banners">
      <Stack direction="column">
        {severities.map((severity) => (
          <ProminentExample severity={severity} key={severity} />
        ))}
      </Stack>
    </StoryExample>
  </Stack>
);

export default meta;
