import { css, cx } from '@emotion/css';
import { useMemo, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';

import { useStyles2 } from '../../themes/ThemeContext';
import { AbstractList } from '../List/AbstractList';

import { VizLegendListItem } from './VizLegendListItem';
import { type VizLegendBaseProps, type VizLegendItem } from './types';

export interface Props<T> extends VizLegendBaseProps<T> {}

/**
 * @internal
 */
export const VizLegendList = <T extends unknown>({
  items,
  itemRenderer: itemRendererProp,
  onLabelMouseOver,
  onLabelMouseOut,
  onLabelClick,
  placement,
  className,
  readonly,
  limit = 0,
  filterAction,
}: Props<T>) => {
  const styles = useStyles2(getStyles);

  const itemRenderer =
    itemRendererProp ??
    ((item: VizLegendItem<T>) => (
      <VizLegendListItem
        item={item}
        onLabelClick={onLabelClick}
        onLabelMouseOver={onLabelMouseOver}
        onLabelMouseOut={onLabelMouseOut}
        readonly={readonly}
        isVisibilityToggle
      />
    ));

  const isRight = placement === 'right';
  const itemClassName = isRight ? styles.itemRight : styles.itemBottom;
  const [listKeys, setListKeys] = useState({ isRight, leftAxis: 1, rightAxis: 2 });

  if (listKeys.isRight !== isRight) {
    const { leftAxis, rightAxis } = listKeys;
    const hasLeftAxis = items.some((item) => item.yAxis === 1);
    setListKeys(hasLeftAxis ? { isRight, leftAxis, rightAxis } : { isRight, leftAxis: rightAxis, rightAxis: leftAxis });
  }

  const sections = useMemo(
    () =>
      isRight
        ? [{ key: listKeys.leftAxis, items, className: undefined }]
        : [
            { key: listKeys.leftAxis, items: items.filter((item) => item.yAxis === 1), className: styles.section },
            {
              key: listKeys.rightAxis,
              items: items.filter((item) => item.yAxis !== 1),
              className: cx(styles.section, styles.sectionRight),
            },
          ].filter((section) => section.items.length > 0),
    [isRight, items, listKeys, styles]
  );

  const getItemKey = (item: VizLegendItem<T>) => `${item.getItemKey ? item.getItemKey() : item.label}`;

  const renderItem = (item: VizLegendItem<T>, index: number) => {
    return <span className={itemClassName}>{itemRenderer(item, index)}</span>;
  };

  return (
    <div className={cx(isRight ? styles.rightWrapper : styles.bottomWrapper, className)}>
      {sections.map((section, index) => (
        <div key={section.key} className={section.className}>
          {index === 0 && filterAction && <span className={itemClassName}>{filterAction}</span>}
          <AbstractList
            inline={!isRight}
            items={section.items}
            renderItem={renderItem}
            getItemKey={getItemKey}
            limit={limit}
          />
        </div>
      ))}
    </div>
  );
};

VizLegendList.displayName = 'VizLegendList';

const getStyles = (theme: GrafanaTheme2) => {
  const itemStyles = css({
    paddingRight: '10px',
    display: 'flex',
    fontSize: theme.typography.bodySmall.fontSize,
    whiteSpace: 'nowrap',
  });

  return {
    itemBottom: itemStyles,
    itemRight: cx(
      itemStyles,
      css({
        marginBottom: theme.spacing(0.5),
      })
    ),
    rightWrapper: css({
      padding: theme.spacing(0.5),
    }),
    bottomWrapper: css({
      display: 'flex',
      flexWrap: 'wrap',
      justifyContent: 'space-between',
      width: '100%',
      padding: theme.spacing(0.5),
      gap: '15px 25px',
    }),
    section: css({
      display: 'flex',
      flexWrap: 'wrap',
    }),
    sectionRight: css({
      justifyContent: 'flex-end',
      flexGrow: 1,
      flexBasis: '50%',
    }),
  };
};
