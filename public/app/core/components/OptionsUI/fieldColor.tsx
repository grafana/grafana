import { css } from '@emotion/css';
import { type CSSProperties, type FC, type FormEvent, useEffect } from 'react';

import {
  type StandardEditorProps,
  FieldColorModeId,
  type SelectableValue,
  type FieldColor,
  fieldColorModeRegistry,
  type FieldColorMode,
  type GrafanaTheme2,
  type FieldColorConfigSettings,
  type FieldColorSeriesByMode,
  type FieldColorAssignment,
  getFieldColorMode,
  isReversibleFieldColorMode,
  supportsFieldColorAssignment,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  useFlagDatavizColorByValue,
  useFlagDatavizExperimentalColorSchemes,
  useFlagDatavizReverseColorScheme,
  useFlagEnableColorblindSafePanelOptions,
  useFlagPieChartGradientColorScheme,
} from '@grafana/runtime/internal';
import { useStyles2, useTheme2, Box, Field, RadioButtonGroup, Select, Stack, Switch } from '@grafana/ui';

import { ColorValueEditor } from './color';

const GRADIENT_DEFAULT_FROM = '#73BF69';
const GRADIENT_DEFAULT_TO = '#F2495C';

type Props = StandardEditorProps<FieldColor | undefined, FieldColorConfigSettings>;

export const FieldColorEditor = ({ value, onChange, item, id }: Props) => {
  const colorblindSafePanelOptions = useFlagEnableColorblindSafePanelOptions();
  const pieChartGradientColorScheme = useFlagPieChartGradientColorScheme();
  const experimentalColorSchemesEnabled = useFlagDatavizExperimentalColorSchemes();
  const reverseColorSchemeEnabled = useFlagDatavizReverseColorScheme();
  const colorByValueEnabled = useFlagDatavizColorByValue();
  const theme = useTheme2();
  const styles = useStyles2(getStyles);

  const colorMode = getFieldColorMode(value?.mode);
  const canReverse = reverseColorSchemeEnabled && isReversibleFieldColorMode(colorMode);
  const reverse = canReverse && Boolean(value?.reverse);
  const canAssign = colorByValueEnabled && supportsFieldColorAssignment(colorMode);
  // Panels that color whole series by a value (bySeriesSupport) reset the value assignment, so it is not offered there
  const canAssignByValue = Boolean(item.settings?.byValueSupport) && !item.settings?.bySeriesSupport;
  const availableOptions = item.settings?.byValueSupport
    ? fieldColorModeRegistry.list()
    : fieldColorModeRegistry.list().filter((m) => !m.isByValue);

  const experimentalColorSchemeModes: string[] = [
    FieldColorModeId.PaletteCategoricalNext,
    FieldColorModeId.PaletteCategoricalNext2,
    FieldColorModeId.PaletteCategoricalNext3,
  ];

  const filteredOptions = availableOptions.filter(
    (option) =>
      !option.excludeFromPicker &&
      (option.id !== FieldColorModeId.PaletteColorblind || colorblindSafePanelOptions) &&
      (!experimentalColorSchemeModes.includes(option.id) || experimentalColorSchemesEnabled) &&
      (option.id !== FieldColorModeId.Gradient || (item.settings?.gradientSupport && pieChartGradientColorScheme))
  );

  const options: Array<SelectableValue<string>> = [];
  // collect any grouped options in this map
  // this allows us to easily push to the child array without having to rescan the options array
  // it also allows us to maintain group position in the order they're first encountered
  const groupMap = new Map<string, Array<SelectableValue<string>>>();

  for (const option of filteredOptions) {
    const suffix = option.isByValue ? ' (by value)' : '';

    const groupName = option.group;
    const selectOption = {
      value: option.id,
      label: `${option.name}${suffix}`,
      description: option.description,
      component() {
        return <FieldColorModeViz mode={reverse ? getFieldColorMode(option.id, true) : option} theme={theme} />;
      },
    };

    if (groupName) {
      let group = groupMap.get(groupName);
      if (!group) {
        group = [];
        groupMap.set(groupName, group);
        options.push({ label: groupName, options: group });
      }
      group.push(selectOption);
    } else {
      options.push(selectOption);
    }
  }

  const onModeChange = (newMode: SelectableValue<string>) => {
    const update: FieldColor = { ...value, mode: newMode.value! };
    // Seed gradient defaults so the pickers are never empty when first selected.
    if (newMode.value === FieldColorModeId.Gradient) {
      update.fixedColor = value?.fixedColor ?? GRADIENT_DEFAULT_FROM;
      update.gradientColorTo = value?.gradientColorTo ?? GRADIENT_DEFAULT_TO;
    }
    onChange(update);
  };

  const onColorChange = (color?: string) => {
    onChange({
      ...value,
      mode,
      fixedColor: color,
    });
  };

  const onGradientColorToChange = (color?: string) => {
    onChange({
      ...value,
      mode,
      gradientColorTo: color,
    });
  };

  const onSeriesModeChange = (seriesBy?: FieldColorSeriesByMode) => {
    onChange({
      ...value,
      mode,
      seriesBy,
    });
  };

  const mode = value?.mode ?? FieldColorModeId.Thresholds;

  const onReverseChange = (event: FormEvent<HTMLInputElement>) => {
    onChange({
      ...value,
      mode,
      reverse: event.currentTarget.checked || undefined,
    });
  };

  const reverseSwitch = canReverse && (
    <Field label={t('options-ui.field-color.reverse-label', 'Reverse colors')} noMargin>
      <Switch id={`${id}-reverse`} value={reverse} onChange={onReverseChange} />
    </Field>
  );

  const assignmentOptions: Array<SelectableValue<FieldColorAssignment>> = [
    {
      label: t('options-ui.field-color.assignment-series-index', 'Series index'),
      value: 'seriesIndex',
      description: t(
        'options-ui.field-color.assignment-series-index-description',
        'Use the next color for each series'
      ),
    },
    {
      label: t('options-ui.field-color.assignment-series-name', 'Series name'),
      value: 'seriesName',
      description: t(
        'options-ui.field-color.assignment-series-name-description',
        'Give each series the same color everywhere its name appears'
      ),
    },
  ];
  if (canAssignByValue) {
    assignmentOptions.push({
      label: t('options-ui.field-color.assignment-value', 'Value'),
      value: 'value',
      description: t(
        'options-ui.field-color.assignment-value-description',
        'Give each value the same color everywhere it appears. Different values can share a color.'
      ),
    });
  }
  const assignment = assignmentOptions.some((o) => o.value === value?.assignment)
    ? value?.assignment
    : colorMode.assignment;

  // A stored assignment this panel cannot offer (e.g. `value` carried in by an override or a dashboard) would
  // still color by value while the radio shows the fallback, so persist the fallback
  const staleAssignment = canAssign && value?.assignment !== undefined && value.assignment !== assignment;
  useEffect(() => {
    if (staleAssignment && value) {
      const { assignment: _stale, ...rest } = value;
      onChange(rest);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [staleAssignment]);

  const onAssignmentChange = (newAssignment: FieldColorAssignment) => {
    onChange({
      ...value,
      mode,
      // The palette's own assignment is implied, so it is not saved
      assignment: newAssignment === colorMode.assignment ? undefined : newAssignment,
    });
  };

  const assignmentRadio = canAssign && (
    <Field label={t('options-ui.field-color.assignment-label', 'Assign colors by')} noMargin>
      <RadioButtonGroup
        id={`${id}-assignment`}
        value={assignment}
        options={assignmentOptions}
        onChange={onAssignmentChange}
      />
    </Field>
  );

  if (mode === FieldColorModeId.Fixed || mode === FieldColorModeId.Shades) {
    return (
      <div className={styles.group}>
        <Select
          minMenuHeight={200}
          options={options}
          value={mode}
          onChange={onModeChange}
          className={styles.select}
          inputId={id}
        />
        <ColorValueEditor value={value?.fixedColor} onChange={onColorChange} />
      </div>
    );
  }

  if (mode === FieldColorModeId.Gradient) {
    return (
      <div className={styles.group}>
        <Select
          minMenuHeight={200}
          options={options}
          value={mode}
          onChange={onModeChange}
          className={styles.select}
          inputId={id}
        />
        <Stack gap={0.5}>
          <ColorValueEditor value={value?.fixedColor ?? GRADIENT_DEFAULT_FROM} onChange={onColorChange} />
          <ColorValueEditor value={value?.gradientColorTo ?? GRADIENT_DEFAULT_TO} onChange={onGradientColorToChange} />
        </Stack>
      </div>
    );
  }

  if (item.settings?.bySeriesSupport && colorMode.isByValue) {
    const seriesModes: Array<SelectableValue<FieldColorSeriesByMode>> = [
      { label: 'Last', value: 'last' },
      { label: 'Min', value: 'min' },
      { label: 'Max', value: 'max' },
    ];

    return (
      <>
        <div style={{ marginBottom: theme.spacing(2) }}>
          <Select minMenuHeight={200} options={options} value={mode} onChange={onModeChange} inputId={id} />
        </div>
        <Box marginBottom={2}>
          <Field noMargin label={t('options-ui.field-color.color-by-label', 'Color series by')}>
            <RadioButtonGroup value={value?.seriesBy ?? 'last'} options={seriesModes} onChange={onSeriesModeChange} />
          </Field>
        </Box>
        {reverseSwitch}
      </>
    );
  }

  if (reverseSwitch || assignmentRadio) {
    return (
      <>
        <div style={{ marginBottom: theme.spacing(2) }}>
          <Select minMenuHeight={200} options={options} value={mode} onChange={onModeChange} inputId={id} />
        </div>
        {reverseSwitch}
        {assignmentRadio}
      </>
    );
  }

  return <Select minMenuHeight={200} options={options} value={mode} onChange={onModeChange} inputId={id} />;
};

interface ModeProps {
  mode: FieldColorMode;
  theme: GrafanaTheme2;
}

const FieldColorModeViz: FC<ModeProps> = ({ mode, theme }) => {
  if (!mode.getColors) {
    return null;
  }

  const colors = mode.getColors(theme).map(theme.visualization.getColorByName);
  const style: CSSProperties = {
    height: '8px',
    width: '100%',
    margin: '2px 0',
    borderRadius: '3px',
    opacity: 1,
  };

  if (mode.isContinuous) {
    style.background = `linear-gradient(90deg, ${colors.join(',')})`;
  } else {
    let gradient = '';
    let lastColor = '';

    for (let i = 0; i < colors.length; i++) {
      const color = colors[i];
      if (gradient === '') {
        gradient = `linear-gradient(90deg, ${color} 0%`;
      } else {
        const valuePercent = i / colors.length;
        const pos = valuePercent * 100;
        gradient += `, ${lastColor} ${pos}%, ${color} ${pos}%`;
      }
      lastColor = color;
    }
    style.background = gradient;
  }

  return <div style={style} />;
};

const getStyles = (theme: GrafanaTheme2) => {
  return {
    group: css({
      display: 'flex',
    }),
    select: css({
      marginRight: theme.spacing(1),
      flexGrow: 1,
    }),
  };
};
