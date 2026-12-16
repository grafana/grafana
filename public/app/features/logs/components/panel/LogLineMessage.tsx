import { type CSSProperties, type ReactNode } from 'react';

import { type LogLineStyles } from './logLineStyles';

interface Props {
  children: ReactNode;
  onClick?: () => void;
  style: CSSProperties;
  styles: LogLineStyles;
}

export const LogLineMessage = ({ children, onClick, style, styles }: Props) => {
  return (
    <div style={style} className={`${styles.logLine} ${styles.logLineMessage}`}>
      {onClick ? (
        <button className={styles.loadMoreButton} onClick={onClick}>
          {children}
        </button>
      ) : (
        children
      )}
    </div>
  );
};
