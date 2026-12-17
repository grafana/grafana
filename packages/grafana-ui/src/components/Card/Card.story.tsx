import { type Meta, type StoryFn } from '@storybook/react';
import React from 'react';

import { Badge } from '../Badge/Badge';
import { Button } from '../Button/Button';
import { Dropdown } from '../Dropdown/Dropdown';
import { IconButton } from '../IconButton/IconButton';
import { Stack } from '../Layout/Stack/Stack';
import { Menu } from '../Menu/Menu';
import { TagList } from '../Tags/TagList';

import { Card } from './Card';
import mdx from './Card.mdx';

const logo = 'https://grafana.com/static/assets/img/apple-touch-icon.png';

const getOverflowMenu = (disabled?: boolean) => (
  <Dropdown
    overlay={
      <Menu>
        <Menu.Item label="Show all dashboards" />
        <Menu.Item label="Delete" destructive />
      </Menu>
    }
  >
    <IconButton name="ellipsis-v" tooltip="More actions" disabled={disabled} />
  </Dropdown>
);

const meta: Meta<typeof Card> = {
  title: 'Layout/Card',
  component: Card,
  parameters: {
    docs: { page: mdx },
    controls: {
      exclude: ['onClick', 'href', 'heading', 'description', 'className', 'noMargin'],
    },
  },
};

/**
 * A basic Card component expects at least a heading, used as a title.
 */
export const Basic: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>Filter by name</Card.Heading>
      <Card.Description>
        Filter data by query. This is useful if you are sharing the results from a different panel that has many queries
        and you want to only visualize a subset of that in this panel.
      </Card.Description>
    </Card>
  );
};

/**
 * For providing metadata elements, which can be any extra information for the card, Card.Meta component should be used.
 * If metadata consists of multiple strings, each of them has to be escaped (wrapped in brackets {}) or better passed in as an array.
 */
export const MultipleMetadataElements: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>Test dashboard</Card.Heading>
      <Card.Meta>{['Folder: Test', 'Views: 100']}</Card.Meta>
    </Card>
  );
};

/**
 * Metadata also accepts HTML elements, which could be styled text, for example.
 * For elements, that are not strings, a `key` prop has to be manually specified.
 * Keep links and buttons out of `Card.Meta`.
 */
export const ComplexMetadataElements: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>Test dashboard</Card.Heading>
      <Card.Meta>
        <>Grafana</>
        <span key="prom-url">https://ops-us-east4.grafana.net/api/prom</span>
      </Card.Meta>
    </Card>
  );
};

/**
 * The separator for multiple metadata elements defaults to a vertical line `|`, but can be customised.
 */
export const MultipleMetadataWithCustomSeparator: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>Test dashboard</Card.Heading>
      <Card.Meta separator={'-'}>{['Grafana', 'https://ops-us-east4.grafana.net/api/prom']}</Card.Meta>
    </Card>
  );
};

/**
 * Tags can be rendered inside the Card, by being wrapped in `Card.Tags` component.
 * Note that this component does not provide any tag styling and that should be handled by the children.
 * It is recommended to use it with Grafana-UI's `TagList` component.
 */
export const Tags: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>Test dashboard</Card.Heading>
      <Card.Description>Card with a list of tags</Card.Description>
      <Card.Tags>
        <TagList tags={['tag1', 'tag2', 'tag3']} onClick={(tag) => console.log(tag)} />
      </Card.Tags>
    </Card>
  );
};

/**
 * Use a `Badge` in `Card.Tags` for system status, such as Enabled, Failed or Paused.
 * Use a `Tag` for short metadata labels, such as environment or category.
 */
export const Status: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>loki-prod</Card.Heading>
      <Card.Meta>{['Loki', 'http://loki-gateway.monitoring.svc:3100']}</Card.Meta>
      <Card.Tags>
        <Badge color="red" text="Failed" />
      </Card.Tags>
    </Card>
  );
};

/**
 * Card can be used as a clickable link item by specifying `href` prop.
 */
export const AsALink: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin href="https://grafana.com" {...args}>
      <Card.Heading>Redirect to Grafana</Card.Heading>
      <Card.Description>Clicking this card will redirect to grafana website</Card.Description>
    </Card>
  );
};

/**
 * Card can be used as a clickable buttons item by specifying `onClick` prop.
 */
export const AsAButton: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin onClick={() => alert('Hello, Grafana!')} {...args}>
      <Card.Heading>Hello, Grafana</Card.Heading>
      <Card.Description>Clicking this card will create an alert</Card.Description>
    </Card>
  );
};

/**
 * To render cards in a list, it is possible to nest them inside `li` items.
 */
export const InsideAListItem: StoryFn<typeof Card> = (args) => {
  return (
    <ul style={{ padding: '20px', listStyle: 'none', display: 'grid', gap: '8px' }}>
      <li>
        <Card noMargin {...args}>
          <Card.Heading>List card item</Card.Heading>
          <Card.Description>Card that is rendered inside li element.</Card.Description>
        </Card>
      </li>
      <li>
        <Card noMargin {...args}>
          <Card.Heading>List card item</Card.Heading>
          <Card.Description>Card that is rendered inside li element.</Card.Description>
        </Card>
      </li>
      <li>
        <Card noMargin {...args}>
          <Card.Heading>List card item</Card.Heading>
          <Card.Description>Card that is rendered inside li element.</Card.Description>
        </Card>
      </li>
      <li>
        <Card noMargin {...args}>
          <Card.Heading>List card item</Card.Heading>
          <Card.Description>Card that is rendered inside li element.</Card.Description>
        </Card>
      </li>
    </ul>
  );
};

/**
 * Cards in a narrow row keep their text inside the card. A word longer than the card breaks across lines.
 */
export const InANarrowRow: StoryFn<typeof Card> = () => {
  const items = [
    { heading: 'Register an application', description: 'Automatically group similar errors and assess criticality' },
    { heading: 'Review recommendations', description: 'Check the recommendations for each configuration' },
    { heading: 'Enjoy out-of-the-box insights', description: 'Insights appear as soon as data arrives' },
  ];
  return (
    <Stack direction="column" gap={2}>
      <div style={{ width: 400 }}>
        <Stack direction="row" gap={2}>
          {items.map(({ heading, description }) => (
            <Card key={heading} noMargin href="#">
              <Card.Heading>{heading}</Card.Heading>
              <Card.Description>{description}</Card.Description>
            </Card>
          ))}
        </Stack>
      </div>
      <div style={{ width: 300 }}>
        <Card noMargin href="#">
          <Card.Heading>Review recommendations</Card.Heading>
          <Card.Figure>
            <img src={logo} alt="Grafana Logo" width="40" height="40" />
          </Card.Figure>
          <Card.Description>Check the recommendations for each configuration</Card.Description>
          <Card.Tags>
            <TagList tags={['production', 'europe', 'critical']} />
          </Card.Tags>
        </Card>
      </div>
      <div style={{ width: 200 }}>
        <Card noMargin href="#">
          <Card.Heading>Internationalizationrecommendations</Card.Heading>
          <Card.Description>Check the recommendations for each configuration</Card.Description>
          <Card.Tags>
            <TagList tags={['production', 'europe', 'critical']} />
          </Card.Tags>
        </Card>
      </div>
    </Stack>
  );
};

/**
 * Cards can also be rendered with media content such as icons or images. Such elements need to be wrapped in `Card.Figure` component.
 */
export const WithMediaElements: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>1-ops-tools1-fallback</Card.Heading>
      <Card.Figure>
        <img src={logo} alt="Grafana Logo" width="40" height="40" />
      </Card.Figure>
      <Card.Meta>Grafana https://ops-us-east4.grafana.net/api/prom</Card.Meta>
    </Card>
  );
};

/**
 * A static card can hold up to two buttons in `Card.Actions`. Put any other actions in an overflow menu
 * in `Card.SecondaryActions`.
 */
export const ActionCards: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>1-ops-tools1-fallback</Card.Heading>
      <Card.Meta>Prometheus https://ops-us-east4.grafana.net/api/prom</Card.Meta>
      <Card.Figure>
        <img src={logo} alt="Prometheus Logo" height="40" width="40" />
      </Card.Figure>
      <Card.Actions>
        <Button key="settings" variant="secondary">
          Settings
        </Button>
        <Button key="explore" variant="secondary">
          Explore
        </Button>
      </Card.Actions>
      <Card.SecondaryActions>{getOverflowMenu()}</Card.SecondaryActions>
    </Card>
  );
};

/**
 * Card can have a disabled state, effectively making it and its actions non-clickable.
 * If there are any actions, they will be disabled instead of the whole card.
 */
export const DisabledState: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin disabled>
      <Card.Heading>1-ops-tools1-fallback</Card.Heading>
      <Card.Meta>Grafana https://ops-us-east4.grafana.net/api/prom</Card.Meta>
      <Card.Figure>
        <img src={logo} alt="Grafana Logo" width="40" height="40" />
      </Card.Figure>
      <Card.Actions>
        <Button key="settings" variant="secondary">
          Settings
        </Button>
        <Button key="explore" variant="secondary">
          Explore
        </Button>
      </Card.Actions>
      <Card.SecondaryActions>{getOverflowMenu(true)}</Card.SecondaryActions>
    </Card>
  );
};

export const Selectable: StoryFn<typeof Card> = () => {
  const [selectedIndex, setSelectedIndex] = React.useState(0);
  const items = ['Option #1', 'Option #2', 'Option #3'];

  return (
    <Stack direction="column" gap={2}>
      {items.map((item, index) => (
        <Card key={item} noMargin isSelected={selectedIndex === index} onClick={() => setSelectedIndex(index)}>
          <Card.Heading>{item}</Card.Heading>
          <Card.Description>This is a really great option, you will not regret it.</Card.Description>
          <Card.Figure>
            <img src={logo} alt="Grafana Logo" width="40" height="40" />
          </Card.Figure>
        </Card>
      ))}
    </Stack>
  );
};

export const Full: StoryFn<typeof Card> = (args) => {
  return (
    <Card noMargin {...args}>
      <Card.Heading>Card title</Card.Heading>
      <Card.Description>
        Description, body text. Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor
        incididunt ut labore et dolore magna aliqua.
      </Card.Description>
      <Card.Meta>
        {['Subtitle', 'Meta info 1', 'Meta info 2']}
        https://ops-us-east4.grafana.net/api/prom
      </Card.Meta>
      <Card.Figure>
        <img src={logo} alt="Prometheus Logo" height="40" width="40" />
      </Card.Figure>
      <Card.Tags>
        <TagList tags={['tag1', 'tag2', 'tag3']} onClick={(tag) => console.log(tag)} />
      </Card.Tags>
      <Card.Actions>
        <Button key="settings" variant="secondary">
          Main action
        </Button>
        <Button key="explore" variant="secondary">
          2nd action
        </Button>
      </Card.Actions>
      <Card.SecondaryActions>{getOverflowMenu()}</Card.SecondaryActions>
    </Card>
  );
};

export default meta;
