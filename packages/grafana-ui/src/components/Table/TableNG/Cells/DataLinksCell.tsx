import { css } from '@emotion/css';
import { memoize } from 'micro-memoize';

import { TABLE } from '../constants';
import { getJustifyContent, isTableCellStylesKeyEqual } from '../styles';
import { type DataLinksCellProps, type TableCellStyles } from '../types';
import { getCellLinks } from '../utils';

export const DataLinksCell = ({ field, rowIdx }: DataLinksCellProps) => {
  const links = getCellLinks(field, rowIdx);

  if (!links?.length) {
    return null;
  }

  return links.map((link, idx) => (
    <a key={idx} onClick={link.onClick} href={link.href} target={link.target}>
      {link.title}
    </a>
  ));
};

export const getStyles: TableCellStyles = memoize(
  (theme, { textWrap, textAlign }) =>
    css({
      ...(textWrap && {
        flexDirection: 'column',
        justifyContent: 'center',
        alignItems: `${getJustifyContent(textAlign)} !important`, // we can't guarantee order, and alignItems is set on a sibling class.
      }),
      '> a': {
        flexWrap: 'nowrap',
        // Stacked links have no space between them, so each one has to be a full-size target.
        ...(textWrap && { minHeight: TABLE.MIN_TARGET_SIZE }),
        ...(!textWrap && {
          paddingInline: theme.spacing(0.5),
          borderRight: `2px solid ${theme.colors.border.medium}`,
          '&:first-child': {
            paddingInlineStart: 0,
          },
          '&:last-of-type': {
            paddingInlineEnd: 0,
            borderRight: 'none',
          },
        }),
      },
    }),
  { isKeyEqual: isTableCellStylesKeyEqual }
);
