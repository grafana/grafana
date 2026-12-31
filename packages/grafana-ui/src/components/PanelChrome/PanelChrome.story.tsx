import { type Meta, type StoryFn } from '@storybook/react';
import { merge } from 'lodash';
import { type CSSProperties, useMemo, useState, type ReactNode } from 'react';
import { useInterval, useToggle } from 'react-use';
import { action } from 'storybook/actions';

import { EventBusSrv, LoadingState, type PanelNotice } from '@grafana/data';
// Storybook-only host setup exercises Grafana's internal status store without exposing it as plugin API.
// eslint-disable-next-line no-restricted-imports
import { PanelStatusStore } from '@grafana/data/internal';

import { DashboardStoryCanvas } from '../../utils/storybook/DashboardStoryCanvas';
import { Button } from '../Button/Button';
import { Combobox } from '../Combobox/Combobox';
import { RadioButtonGroup } from '../Forms/RadioButtonGroup/RadioButtonGroup';
import { Icon } from '../Icon/Icon';
import { Input } from '../Input/Input';
import { Stack } from '../Layout/Stack/Stack';
import { TextLink } from '../Link/TextLink';
import { Menu } from '../Menu/Menu';
import { Popover } from '../Tooltip/Popover';

import { type PanelChromeProps } from './PanelChrome';
import mdx from './PanelChrome.mdx';
import { PanelContextProvider, usePanelContext } from './PanelContext';
import { PanelStatusActions } from './PanelStatusActions';
import { usePanelNotices, usePanelStatusSnapshot } from './usePanelNotices';

import { PanelChrome } from '.';

function NoticeDemo() {
  const [resolved, setResolved] = useState(false);
  const items = useMemo<PanelNotice[]>(
    () =>
      resolved
        ? []
        : [
            {
              id: 'field',
              severity: 'error',
              text: 'Choose a numeric field for this visualization.',
              actions: [{ id: 'choose', label: 'Use first numeric field', onClick: () => setResolved(true) }],
            },
            { id: 'partial', severity: 'warning', text: 'Only the first 100 series are shown.' },
            { id: 'info', severity: 'info', text: 'This visualization uses local time.' },
          ],
    [resolved]
  );
  usePanelNotices(items);
  return <div>Open the panel status, then Inspect to see status actions.</div>;
}

function NoticeInspectorDemo() {
  const { notices } = usePanelContext();
  const { items } = usePanelStatusSnapshot(notices);
  return (
    <section aria-label="Status inspector">
      {items.map((item) => (
        <div key={item.id}>
          <p>{item.text}</p>
          <PanelStatusActions statusItem={item} />
        </div>
      ))}
    </section>
  );
}

export const PanelNotices: StoryFn<typeof PanelChrome> = () => {
  const [showInspector, setShowInspector] = useState(false);
  const [context] = useState(() => ({
    notices: new PanelStatusStore(),
    eventBus: new EventBusSrv(),
    eventsScope: 'story',
    onOpenInspector: () => setShowInspector(true),
  }));
  return (
    <PanelContextProvider value={context}>
      <PanelChrome width={500} height={200} title="Notices and actions">
        {() => <NoticeDemo />}
      </PanelChrome>
      {showInspector && <NoticeInspectorDemo />}
    </PanelContextProvider>
  );
};

const PANEL_WIDTH = 400;
const PANEL_HEIGHT = 150;

const meta: Meta<typeof PanelChrome> = {
  title: 'Plugins/PanelChrome',
  component: PanelChrome,
  parameters: {
    controls: {
      exclude: ['children'],
    },
    docs: {
      page: mdx,
    },
  },
};

function getContentStyle(): CSSProperties {
  return {
    background: 'rgba(230,0,0,0.05)',
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
  };
}

function renderPanel(content: string, overrides?: Partial<PanelChromeProps>) {
  const props: PanelChromeProps = {
    width: PANEL_WIDTH,
    height: PANEL_HEIGHT,
    children: () => undefined,
  };

  merge(props, overrides);

  const contentStyle = getContentStyle();

  return (
    <PanelChrome {...props}>
      {(innerWidth: number, innerHeight: number) => {
        return <div style={{ width: innerWidth, height: innerHeight, ...contentStyle }}>{content}</div>;
      }}
    </PanelChrome>
  );
}

function renderCollapsiblePanel(name: string, overrides?: Partial<PanelChromeProps>) {
  const props: PanelChromeProps = {
    width: PANEL_WIDTH,
    height: PANEL_HEIGHT,
    children: () => undefined,
    collapsible: true,
  };

  merge(props, overrides);

  const contentStyle = getContentStyle();

  const ControlledCollapseComponent = () => {
    const [collapsed, toggleCollapsed] = useToggle(false);

    return (
      <PanelChrome {...props} collapsed={collapsed} onToggleCollapse={toggleCollapsed}>
        {(innerWidth: number, innerHeight: number) => {
          return <div style={{ width: innerWidth, height: innerHeight, ...contentStyle }}>{name}</div>;
        }}
      </PanelChrome>
    );
  };

  return <ControlledCollapseComponent />;
}

const menu = (
  <Menu>
    <Menu.Item label="View" icon="eye" />
    <Menu.Item label="Edit" icon="edit" />
    <Menu.Item label="Share" icon="share-alt" />
    <Menu.Item label="Explore" icon="compass" />
    <Menu.Item
      label="Inspect"
      icon="info-circle"
      childItems={[
        <Menu.Item key="subitem1" label="Data" />,
        <Menu.Item key="subitem2" label="Query" />,
        <Menu.Item key="subitem3" label="Panel JSON" />,
      ]}
    />
    <Menu.Item
      label="More"
      icon="cube"
      childItems={[
        <Menu.Item key="subitem1" label="Duplicate" />,
        <Menu.Item key="subitem2" label="Copy" />,
        <Menu.Item key="subitem3" label="Create library panel" />,
        <Menu.Item key="subitem4" label="Hide legend" />,
        <Menu.Item key="subitem5" label="Get help" />,
      ]}
    />
    <Menu.Divider />
    <Menu.Item label="Remove" icon="trash-alt" />
  </Menu>
);

export const Examples = () => {
  const [loading, setLoading] = useState(true);

  useInterval(() => setLoading(true), 5000);

  return (
    <DashboardStoryCanvas>
      <div>
        <Stack gap={2} alignItems="flex-start" wrap="wrap">
          {renderPanel('Content', {
            title: 'Panel with statusMessage',
            statusMessage: 'Error text',
            statusMessageOnClick: action('ErrorIndicator: onClick fired'),
          })}
          {renderPanel('Content', {
            padding: 'none',
            title: 'Panel with statusMessage and no padding',
            statusMessage: 'Error text',
            statusMessageOnClick: action('ErrorIndicator: onClick fired'),
          })}
          {renderPanel('Content', {
            loadingState: LoadingState.Error,
            title: 'loadingState is Error, no statusMessage',
          })}
          {renderPanel('Content', {
            title: 'With description',
            description: 'This is a description',
          })}
          {renderPanel('Content', {
            title: 'With a subtitle',
            subtitle: 'This is a sub title with',
          })}
          {renderPanel('Content', {
            title: 'loadingState is Streaming',
            loadingState: LoadingState.Streaming,
          })}

          {renderPanel('Content', {
            title: 'loadingState is Loading',
            loadingState: LoadingState.Loading,
          })}

          {renderPanel('Default panel: no non-required props')}
          {renderPanel('Content', {
            padding: 'none',
            title: 'No padding',
          })}
          {renderPanel('Content', {
            title: 'Very long title that should get ellipsis when there is no more space',
          })}
          {renderPanel('Content', {
            title: 'No title, streaming loadingState',
            loadingState: LoadingState.Streaming,
          })}
          {renderPanel('Content', {
            title: 'Error status, menu',
            menu,
            statusMessage: 'Error text',
            statusMessageOnClick: action('ErrorIndicator: onClick fired'),
          })}
          {renderPanel('Content', {
            padding: 'none',
            title: 'No padding; has statusMessage, menu',
            menu,
            statusMessage: 'Error text',
            statusMessageOnClick: action('ErrorIndicator: onClick fired'),
          })}
          {renderPanel('Content', {
            title: 'No title, loadingState is Error, no statusMessage, menu',
            menu,
            loadingState: LoadingState.Error,
          })}
          {renderPanel('Content', {
            title: 'loadingState is Streaming, menu',
            menu,
            loadingState: LoadingState.Streaming,
          })}
          {renderPanel('Content', {
            title: 'loadingState is Loading, menu',
            menu,
            loadingState: LoadingState.Loading,
          })}
          {renderPanel('Content', {
            padding: 'none',
            title: 'No padding, deprecated loading indicator',
            leftItems: [
              <PanelChrome.LoadingIndicator
                loading={loading}
                onCancel={() => setLoading(false)}
                key="loading-indicator"
              />,
            ],
          })}
          {renderPanel('Content', {
            title: 'Display mode = transparent',
            displayMode: 'transparent',
            menu,
          })}
          {renderPanel('Content', {
            title: 'Actions with button no menu',
            actions: (
              <Button size="sm" variant="secondary" key="A">
                Breakdown
              </Button>
            ),
          })}
          {renderPanel('Content', {
            title: 'Actions with button',
            subtitle: 'And a is a subtitle that has more detail',
            actions: (
              <Button size="sm" variant="secondary" key="A">
                Breakdown
              </Button>
            ),
          })}
          {renderPanel('Content', {
            title: 'Panel with two actions',
            actions: [
              <Button size="sm" variant="secondary" key="A">
                Breakdown
              </Button>,
              <Button aria-label="Close" size="sm" variant="secondary" icon="times" key="B" />,
            ],
          })}
          {renderPanel('Content', {
            title: 'With radio button',
            actions: [
              <RadioButtonGroup
                key="radio-button-group"
                size="sm"
                value="A"
                options={[
                  { label: 'Graph', value: 'A' },
                  { label: 'Table', value: 'B' },
                ]}
              />,
            ],
          })}
          {renderCollapsiblePanel('Content', {
            title: 'Collapsible panel',
            collapsible: true,
          })}
          {renderPanel('Content', {
            title: 'Menu always visible',
            showMenuAlways: true,
            menu,
          })}
          {renderPanel('Content', {
            title: 'Panel with action link',
            actions: (
              <TextLink external href="http://www.example.com/some/page">
                Error details
              </TextLink>
            ),
          })}
          {renderPanel('Content', {
            title: 'Action and menu (should be rare)',
            menu,
            actions: (
              <Button size="sm" variant="secondary">
                Breakdown
              </Button>
            ),
          })}
          {renderPanel('Not ideal as the space in header does not fit inputs', {
            title: 'With select in header',
            actions: (
              <Combobox
                value="Hello"
                options={[{ label: 'hello', value: 'Hello' }]}
                onChange={() => {}}
                aria-label="Select option"
              />
            ),
          })}
          {renderPanel('Content', {
            title: 'With empty subheader element',
            menu,
            subHeaderContent: <></>,
          })}
        </Stack>
      </div>
    </DashboardStoryCanvas>
  );
};

function GroupByHeaderAction() {
  const [reference, setReference] = useState<HTMLButtonElement | null>(null);

  return (
    <div className="show-on-hover">
      <Button
        variant="secondary"
        size="sm"
        fill="text"
        aria-expanded={reference !== null}
        onClick={(event) => setReference(event.currentTarget)}
      >
        Group by
        <Icon name="angle-down" />
      </Button>
      {reference && (
        <Popover
          show
          placement="bottom-start"
          referenceElement={reference}
          content={
            <Stack direction="column">
              <Input aria-label="Search group keys" />
              <Button onClick={() => setReference(null)}>Close</Button>
            </Stack>
          }
        />
      )}
    </div>
  );
}

export const GroupByHeader = () => {
  const [grouping, setGrouping] = useState(true);

  return (
    <DashboardStoryCanvas>
      <Button onClick={() => setGrouping(!grouping)}>Toggle grouping</Button>
      <Stack gap={2}>
        {[110, 210, 420].map((width) => (
          <PanelChrome
            key={width}
            width={width}
            height={150}
            title={`Panel title ${width}`}
            description="Panel description"
            menu={menu}
            actions={grouping ? <GroupByHeaderAction /> : undefined}
          >
            {() => '192 Mil'}
          </PanelChrome>
        ))}
      </Stack>
    </DashboardStoryCanvas>
  );
};

export const ExamplesHoverHeader = () => {
  return (
    <DashboardStoryCanvas>
      <div>
        <Stack gap={2} alignItems="flex-start" wrap="wrap">
          {renderPanel('Title items, menu, hover header', {
            title: 'Default title with description',
            description: 'This is a description',
            menu,
            hoverHeader: true,
            dragClass: 'draggable',
            titleItems: (
              <PanelChrome.TitleItem title="Online">
                <Icon name="heart" />
              </PanelChrome.TitleItem>
            ),
          })}
          {renderPanel('Multiple title items', {
            title: 'Default title',
            menu,
            hoverHeader: true,
            dragClass: 'draggable',
            titleItems: [
              <PanelChrome.TitleItem title="Online" key="A">
                <Icon name="heart" />
              </PanelChrome.TitleItem>,
              <PanelChrome.TitleItem title="Link" key="B" onClick={() => {}}>
                <Icon name="external-link-alt" />
              </PanelChrome.TitleItem>,
            ],
          })}
          {renderPanel('Hover header, loading loadingState', {
            loadingState: LoadingState.Loading,
            hoverHeader: true,
            title: 'I am a hover header',
            dragClass: 'draggable',
          })}
          {renderPanel('No title, Hover header', {
            hoverHeader: true,
            dragClass: 'draggable',
          })}
          {renderPanel('Should not have drag icon', {
            title: 'No drag icon',
            hoverHeader: true,
          })}
          {renderPanel('With action link', {
            title: 'With link in hover header',
            hoverHeader: true,
            actions: (
              <TextLink external href="http://www.example.com/some/page">
                Error details
              </TextLink>
            ),
          })}
        </Stack>
      </div>
    </DashboardStoryCanvas>
  );
};

export const EmptySubHeader = () => (
  <DashboardStoryCanvas>
    <Stack gap={2}>
      <div data-testid="panel-without-subheader">
        {renderPanel('Panel content', { title: 'Panel without subheader' })}
      </div>
      <div data-testid="panel-with-empty-subheader">
        {renderPanel('Panel content', { title: 'Panel with empty subheader', subHeaderContent: <></> })}
      </div>
    </Stack>
  </DashboardStoryCanvas>
);

export const Basic: StoryFn<typeof PanelChrome> = (overrides?: Partial<PanelChromeProps>) => {
  const args = {
    width: 400,
    height: 200,
    title: 'Very long title that should get ellipsis when there is no more space',
    description:
      overrides?.description ??
      'Description text with very long descriptive words that describe what is going on in the panel and not beyond. Or maybe beyond, not up to us.',
    menu,
    children: () => undefined,
  };

  merge(args, overrides);

  const contentStyle = getContentStyle();

  return (
    <PanelChrome {...args}>
      {(width: number, height: number) => (
        <div style={{ height, width, ...contentStyle }}>Panel in a loading state</div>
      )}
    </PanelChrome>
  );
};

const Default: ReactNode = [];
const LoadingIcon = [
  <PanelChrome.LoadingIndicator key="loadingIndicator" loading onCancel={action('LoadingIndicator: onCancel fired')} />,
];

const leftItems = { LoadingIcon, Default };

Basic.argTypes = {
  description: { control: { type: 'text' } },
  title: { control: { type: 'text' } },
  subtitle: { control: { type: 'text' } },
  leftItems: {
    options: Object.keys(leftItems),
    mapping: leftItems,
    control: {
      type: 'select',
      labels: {
        LoadingIcon: 'With loading icon',
        Default: 'Default (no elements)',
      },
    },
  },
};

export default meta;
