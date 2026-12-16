import { css } from '@emotion/css';
import { useEffect, useRef, useState } from 'react';

import { type GrafanaTheme2, type QueryEditorProps } from '@grafana/data';
import { Box, InlineField, Input, TagsInput, useStyles2 } from '@grafana/ui';

import { type GraphiteDatasource } from '../datasource';
import { type GraphiteQuery, type GraphiteOptions } from '../types';

export const AnnotationEditor = (props: QueryEditorProps<GraphiteDatasource, GraphiteQuery, GraphiteOptions>) => {
  const { query, onChange, onRunQuery } = props;
  const [target, setTarget] = useState<string>(query.target ?? '');
  const [tags, setTags] = useState<string[]>(query.tags ?? []);
  const runQueryAfterUpdate = useRef(false);

  // The preview runs once the committed edit comes back as the query prop, because onRunQuery can still read the
  // previous query until the parent re-renders
  useEffect(() => {
    if (runQueryAfterUpdate.current) {
      runQueryAfterUpdate.current = false;
      onRunQuery();
    }
  }, [query, onRunQuery]);

  const updateValue = <K extends keyof GraphiteQuery, V extends GraphiteQuery[K]>(key: K, val: V) => {
    // Blurring the target input without typing commits the same value, which needs no new query
    const changed = key === 'target' ? (query.target ?? '') !== val : true;
    if (key === 'tags') {
      onChange({
        ...query,
        [key]: val,
        fromAnnotations: true,
        queryType: key,
      });
    } else {
      onChange({
        ...query,
        [key]: val,
        fromAnnotations: true,
        textEditor: true,
      });
    }
    // Ask for a preview run once an edit is committed, instead of relying on the annotation editor
    // re-running the query on every change
    if (changed) {
      runQueryAfterUpdate.current = true;
    }
  };

  const onTagsChange = (tagsInput: string[]) => {
    setTags(tagsInput);
    updateValue('tags', tagsInput);
  };
  const styles = useStyles2(getStyles);

  return (
    <Box marginBottom={5}>
      <InlineField label="Graphite Query" labelWidth={24} grow>
        <Input
          value={target}
          onChange={(e) => setTarget(e.currentTarget.value || '')}
          onBlur={() => updateValue('target', target)}
          placeholder="Example: statsd.application.counters.*.count"
        />
      </InlineField>

      <h5 className={styles.heading}>Or</h5>

      <InlineField label="Graphite events tags" labelWidth={24}>
        <TagsInput id="tags-input" width={50} tags={tags} onChange={onTagsChange} placeholder="Example: event_tag" />
      </InlineField>
    </Box>
  );
};

const getStyles = (theme: GrafanaTheme2) => ({
  heading: css({
    fontSize: theme.typography.body.fontSize,
    marginBottom: theme.spacing(1),
  }),
});
