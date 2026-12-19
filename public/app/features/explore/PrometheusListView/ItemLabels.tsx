import { css } from '@emotion/css';

import { type Field, type GrafanaTheme2 } from '@grafana/data';
import { InstantQueryRefIdIndex } from '@grafana/prometheus';
import { useStyles2 } from '@grafana/ui';

import { getRawListItemColumnWidth } from './rawListLayout';

const getItemLabelsStyles = (theme: GrafanaTheme2, expanded: boolean, totalNumberOfValues: number) => {
  return {
    valueNavigation: css({
      width: getRawListItemColumnWidth(totalNumberOfValues),
      fontWeight: 'bold',
    }),
    valueNavigationWrapper: css({
      display: 'flex',
      justifyContent: 'flex-end',
    }),
    itemLabelsWrap: css({
      borderBottom: expanded ? `1px solid ${theme.colors.border.medium}` : '',
    }),
  };
};

export const formatValueName = (name: string): string => {
  if (name.includes(InstantQueryRefIdIndex)) {
    return name.replace(InstantQueryRefIdIndex, '');
  }
  return name;
};

export const ItemLabels = ({ valueLabels, expanded }: { valueLabels: Field[]; expanded: boolean }) => {
  const styles = useStyles2(getItemLabelsStyles, expanded, valueLabels.length);

  return (
    <div className={styles.itemLabelsWrap}>
      <div className={styles.valueNavigationWrapper}>
        {valueLabels.map((value, index) => (
          <span className={styles.valueNavigation} key={value.name}>
            {formatValueName(value.name)}
          </span>
        ))}
      </div>
    </div>
  );
};
