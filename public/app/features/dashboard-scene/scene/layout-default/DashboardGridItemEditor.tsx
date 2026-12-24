import { useCallback } from 'react';

import { type SelectableValue } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { sceneGraph, SceneGridLayout } from '@grafana/scenes';
import { RadioButtonGroup, Select, TextLink } from '@grafana/ui';
import { isDashboardNewLayoutsEnabled } from 'app/features/dashboard/api/utils';
import { OptionsPaneCategoryDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneCategoryDescriptor';
import { OptionsPaneItemDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneItemDescriptor';
import { RepeatRowSelect2 } from 'app/features/dashboard/components/RepeatRowSelect/RepeatRowSelect';

import { edit } from '../../actions/utils/edit';
import { getConditionalRenderingEditor } from '../../conditional-rendering/utils/getConditionalRenderingEditor';
import { type DashboardEditActionEventPayload } from '../../sidebar/events';
import { trackPanelSettingChange } from '../../utils/trackPanelSettingChange';
import { getDashboardSceneFor } from '../../utils/utils';
import { captureLayout } from '../layouts-shared/layoutItems';

import { type DashboardGridItem } from './DashboardGridItem';

export function getDashboardGridItemOptions(gridItem: DashboardGridItem): OptionsPaneCategoryDescriptor[] {
  const categoryId = 'repeat-options';
  const repeatCategory = new OptionsPaneCategoryDescriptor({
    title: t('dashboard.default-layout.item-options.repeat.title', 'Repeat options'),
    id: categoryId,
    isOpenDefault: false,
  })
    .addItem(
      new OptionsPaneItemDescriptor({
        title: t('dashboard.default-layout.item-options.repeat.variable.title', 'Repeat by variable'),
        id: `${categoryId}-repeat-by-variable`,
        description: t(
          'dashboard.default-layout.item-options.repeat.variable.description',
          'Repeat this panel for each value in the selected variable. This is not visible while in edit mode. You need to go back to dashboard and then update the variable or reload the dashboard.'
        ),
        render: (descriptor) => <RepeatByOption id={descriptor.props.id} gridItem={gridItem} />,
      })
    )
    .addItem(
      new OptionsPaneItemDescriptor({
        title: t('dashboard.default-layout.item-options.repeat.direction.title', 'Repeat direction'),
        id: `${categoryId}-repeat-direction`,
        useShowIf: () => {
          const { variableName } = gridItem.useState();
          return Boolean(variableName);
        },
        render: () => <RepeatDirectionOption gridItem={gridItem} />,
      })
    )
    .addItem(
      new OptionsPaneItemDescriptor({
        title: t('dashboard.default-layout.item-options.repeat.max', 'Max per row'),
        id: `${categoryId}-max-per-row`,
        useShowIf: () => {
          const { variableName, repeatDirection } = gridItem.useState();
          return Boolean(variableName) && repeatDirection !== 'v';
        },
        render: (descriptor) => <MaxPerRowOption id={descriptor.props.id} gridItem={gridItem} />,
      })
    );

  const conditionalRenderingCategory = getConditionalRenderingEditor(
    undefined,
    <div>
      <Trans i18nKey="dashboard.conditional-rendering.editor.not-supported-for-custom-grid">
        Show/hide rules aren&apos;t supported for panels in the Custom panel layout. Change the panel layout to Auto
        grid to enable this feature.
      </Trans>
      <div>
        <TextLink
          href="https://grafana.com/docs/grafana/latest/dashboards/build-dashboards/create-dynamic-dashboard/#configure-showhide-rules"
          external
        >
          <Trans i18nKey="dashboard.conditional-rendering.editor.learn-more">Learn more</Trans>
        </TextLink>
      </div>
    </div>
  );

  const options = [repeatCategory];

  if (isDashboardNewLayoutsEnabled()) {
    options.push(conditionalRenderingCategory);
  }

  return options;
}

interface OptionComponentProps {
  gridItem: DashboardGridItem;
}

function editRepeatOption(
  gridItem: DashboardGridItem,
  { perform, ...action }: Pick<DashboardEditActionEventPayload, 'meta' | 'description' | 'perform'>
) {
  const dashboard = getDashboardSceneFor(gridItem);
  const grid = sceneGraph.getAncestor(gridItem, SceneGridLayout);
  let changeOptions = perform;
  let restoreLayout = () => {};

  const runNextStep = () => {
    const { variableName, repeatDirection, maxPerRow } = gridItem.state;
    const restoreCurrentLayout = captureLayout(grid, gridItem);

    changeOptions();
    if (!dashboard.state.editPanel) {
      gridItem.handleEditChange();
    }
    restoreLayout();

    restoreLayout = restoreCurrentLayout;
    changeOptions = () => {
      gridItem.setRepeatByVariable(variableName);
      gridItem.setState({ repeatDirection, maxPerRow });
      gridItem.handleVariableName();
    };
  };

  edit({
    ...action,
    source: dashboard.state.editPanel ? gridItem : grid,
    perform: runNextStep,
    undo: runNextStep,
  });
}

function RepeatDirectionOption({ gridItem }: OptionComponentProps) {
  const { repeatDirection } = gridItem.useState();

  const directionOptions: Array<SelectableValue<'h' | 'v'>> = [
    { label: t('dashboard.default-layout.item-options.repeat.direction.horizontal', 'Horizontal'), value: 'h' },
    { label: t('dashboard.default-layout.item-options.repeat.direction.vertical', 'Vertical'), value: 'v' },
  ];

  return (
    <RadioButtonGroup
      options={directionOptions}
      value={repeatDirection ?? 'h'}
      onChange={(value) => {
        editRepeatOption(gridItem, {
          meta: { actionId: 'panel.changeRepeatDirection' },
          description: t('dashboard.edit-actions.panel-repeat-direction', 'Repeat direction'),
          perform: () => gridItem.setRepeatDirection(value),
        });
        if (value !== (repeatDirection ?? 'h')) {
          trackPanelSettingChange(gridItem.state.body, 'change_panel_repeat_direction');
        }
      }}
    />
  );
}

function MaxPerRowOption({ gridItem, id }: OptionComponentProps & { id?: string }) {
  const { maxPerRow } = gridItem.useState();
  const maxPerRowOptions: Array<SelectableValue<number>> = [2, 3, 4, 6, 8, 12].map((value) => ({
    label: value.toString(),
    value,
  }));

  return (
    <Select
      id={id}
      options={maxPerRowOptions}
      value={maxPerRow ?? 4}
      onChange={(value) => {
        editRepeatOption(gridItem, {
          meta: { actionId: 'panel.changeMaxPerRow' },
          description: t('dashboard.edit-actions.panel-max-repeats-per-row', 'Max repeats per row'),
          perform: () => gridItem.setMaxPerRow(value.value),
        });
        if (value.value !== (maxPerRow ?? 4)) {
          trackPanelSettingChange(gridItem.state.body, 'change_panel_max_per_row');
        }
      }}
    />
  );
}

function RepeatByOption({ gridItem, id }: OptionComponentProps & { id?: string }) {
  const { variableName, width } = gridItem.useState();

  const handleStateChange = useCallback(
    (value?: string) => {
      gridItem.setRepeatByVariable(value);
      gridItem.handleVariableName();

      if (width !== 24) {
        gridItem.setState({ width: 24 });
        sceneGraph.getAncestor(gridItem, SceneGridLayout).forceRender();
      }
    },
    [gridItem, width]
  );

  const handleChange = useCallback(
    (value?: string) => {
      if (value !== variableName) {
        editRepeatOption(gridItem, {
          meta: { actionId: 'panel.changeRepeat', scope: 'custom-grid' },
          description: t('dashboard.edit-actions.panel-repeat-variable', 'Panel repeat by'),
          perform: () => handleStateChange(value),
        });
        trackPanelSettingChange(gridItem.state.body, 'change_panel_repeat');
      }
    },
    [gridItem, handleStateChange, variableName]
  );

  return <RepeatRowSelect2 id={id} sceneContext={gridItem} repeat={variableName} onChange={handleChange} />;
}
