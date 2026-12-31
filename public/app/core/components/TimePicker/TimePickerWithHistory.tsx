import { useMemo, useSyncExternalStore } from 'react';

import { AppEvents, rangeUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { useFlagGrafanaResponsiveTimePickerTabs } from '@grafana/runtime/internal';
import {
  type ExperimentalTimeRangePickerProps as TimeRangePickerProps,
  ExperimentalTimeRangePicker as TimeRangePicker,
} from '@grafana/ui/internal';
import { appEvents } from 'app/core/app_events';
import {
  appendToTimePickerHistory,
  getTimePickerHistorySnapshot,
  readTimePickerHistory,
  subscribeToTimePickerHistory,
} from 'app/core/utils/timePickerHistory';

interface Props extends Omit<TimeRangePickerProps, 'history' | 'theme'> {}

export const TimePickerWithHistory = (props: Props) => {
  const tabsEnabled = useFlagGrafanaResponsiveTimePickerTabs();
  const pickerProps = {
    ...props,
    onError: (error?: string) =>
      appEvents.emit(AppEvents.alertError, [
        t('time-picker.copy-paste.default-error-title', 'Invalid time range'),
        t('time-picker.copy-paste.default-error-message', `{{error}} is not a valid time range`, { error }),
      ]),
    compactDesign: props.compactDesign ?? (tabsEnabled ? 'tabs' : 'legacy'),
  } satisfies Props;
  if (props.hideHistory) {
    return <TimeRangePicker {...pickerProps} />;
  }

  return <HistoryPicker {...pickerProps} />;
};

function HistoryPicker(props: Props) {
  const snapshot = useSyncExternalStore(subscribeToTimePickerHistory, getTimePickerHistorySnapshot);
  const history = useMemo(
    () =>
      readTimePickerHistory(snapshot).map((item) =>
        rangeUtil.convertRawToRange(item, 'utc', undefined, 'YYYY-MM-DD HH:mm:ss')
      ),
    [snapshot]
  );

  return (
    <TimeRangePicker
      {...props}
      history={history}
      onChange={(value) => {
        appendToTimePickerHistory(value.raw);
        props.onChange(value);
      }}
    />
  );
}
