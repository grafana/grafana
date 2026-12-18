import { InlineLabel } from '@grafana/ui';

interface Props {
  label: string;
}

export const ConditionSegment = ({ label }: Props) => {
  return (
    <InlineLabel as="span" width="auto" className="query-keyword">
      {label}
    </InlineLabel>
  );
};
