import { css } from '@emotion/css';
import { useEffect, useRef, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Icon, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

import { docsVideoPlayed } from '../../analytics/main';

import { usePluginDocs } from './PluginDocsContext';

interface Props {
  videoId: string;
  title: string;
}

export function YouTubeFacade({ videoId, title }: Props) {
  const styles = useStyles2(getStyles);
  const docs = usePluginDocs();
  const [playing, setPlaying] = useState(false);
  const encodedId = encodeURIComponent(videoId);
  const iframeRef = useRef<HTMLIFrameElement>(null);

  useEffect(() => {
    if (playing) {
      iframeRef.current?.focus();
    }
  }, [playing]);

  return (
    <div className={styles.wrapper}>
      {playing ? (
        <iframe
          ref={iframeRef}
          className={styles.fill}
          src={`https://www.youtube-nocookie.com/embed/${encodedId}?autoplay=1&rel=0`}
          title={title}
          allow="autoplay; encrypted-media; picture-in-picture; fullscreen"
          allowFullScreen
        />
      ) : (
        <button
          type="button"
          className={styles.button}
          aria-label={t('plugins.plugin-docs.video.play', 'Play video: {{title}}', { title })}
          onClick={() => {
            setPlaying(true);
            if (docs?.page) {
              docsVideoPlayed({ ...docs.tracking, doc: docs.page.slug, video_id: videoId });
            }
          }}
        >
          <img
            className={styles.fill}
            src={`https://i.ytimg.com/vi/${encodedId}/hqdefault.jpg`}
            alt=""
            loading="lazy"
            decoding="async"
          />
          <span className={styles.scrim} />
          <span className={styles.play}>
            <Icon name="play" size="xxl" />
          </span>
        </button>
      )}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  wrapper: css({
    position: 'relative',
    width: '100%',
    maxWidth: 720,
    aspectRatio: '16 / 9',
    marginBottom: theme.spacing(2),
    borderRadius: theme.shape.radius.default,
    overflow: 'hidden',
    background: 'rgb(0, 0, 0)',
  }),
  fill: css({
    position: 'absolute',
    inset: 0,
    width: '100%',
    height: '100%',
    border: 0,
    objectFit: 'cover',
  }),
  button: css({
    position: 'absolute',
    inset: 0,
    width: '100%',
    height: '100%',
    padding: 0,
    border: 0,
    background: 'none',
    cursor: 'pointer',
    '&:focus-visible': getFocusStyles(theme),
  }),
  scrim: css({
    position: 'absolute',
    inset: 0,
    background: 'rgba(0, 0, 0, 0.35)',
  }),
  play: css({
    position: 'absolute',
    top: '50%',
    left: '50%',
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    width: 72,
    height: 72,
    transform: 'translate(-50%, -50%)',
    borderRadius: theme.shape.radius.circle,
    background: 'rgba(0, 0, 0, 0.7)',
    color: 'rgb(255, 255, 255)',
  }),
});
