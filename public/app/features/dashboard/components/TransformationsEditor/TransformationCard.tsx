import { cx } from '@emotion/css';

import {
  type DataFrame,
  type TransformerRegistryItem,
  TransformationApplicabilityLevels,
  standardTransformersRegistry,
} from '@grafana/data';
import { selectors } from '@grafana/e2e-selectors';
import { Badge, Card, IconButton, Stack, Text, useStyles2, useTheme2 } from '@grafana/ui';
import { PluginStateInfo } from 'app/features/plugins/components/PluginStateInfo';

import { getCardStyles } from './getCardStyles';

export interface TransformationCardProps {
  data?: DataFrame[];
  fullWidth?: boolean;
  onClick: (id: string) => void;
  /** Set when the card is rendered inside a role="list" container */
  role?: 'listitem';
  showIllustrations?: boolean;
  showPluginState?: boolean;
  showTags?: boolean;
  /** Defaults to the `TransformTab.newTransform` selector */
  testId?: string;
  transform: TransformerRegistryItem;
}

export function TransformationCard({
  data = [],
  fullWidth = false,
  onClick,
  role,
  showIllustrations,
  showPluginState = true,
  showTags = true,
  testId,
  transform,
}: TransformationCardProps) {
  const theme = useTheme2();
  const styles = useStyles2(getCardStyles, fullWidth);

  let applicabilityScore = TransformationApplicabilityLevels.Applicable;
  if (data.length > 0 && transform.isApplicable !== undefined) {
    applicabilityScore = transform.isApplicable(data);
  }
  const isApplicable = applicabilityScore > 0;

  let applicabilityDescription = null;
  if (data.length > 0 && transform.isApplicableDescription !== undefined) {
    if (typeof transform.isApplicableDescription === 'function') {
      applicabilityDescription = transform.isApplicableDescription(data);
    } else {
      applicabilityDescription = transform.isApplicableDescription;
    }
  }

  const cardClasses = cx(styles.baseCard, { [styles.cardDisabled]: !isApplicable });
  const imageUrl = theme.isDark ? transform.imageDark : transform.imageLight;
  const description = standardTransformersRegistry.getIfExists(transform.id)?.description;

  return (
    <Card
      className={cardClasses}
      data-testid={testId ?? selectors.components.TransformTab.newTransform(transform.name)}
      onClick={() => onClick(transform.id)}
      noMargin
      role={role}
    >
      <Card.Heading>
        <Stack alignItems="center" justifyContent="space-between">
          {transform.name}
          {showPluginState && <PluginStateInfo state={transform.state} />}
        </Stack>
        {showTags && transform.tags && transform.tags.size > 0 && (
          <div className={styles.tagsWrapper}>
            {Array.from(transform.tags).map((tag) => (
              <Badge color="darkgrey" icon="tag-alt" key={tag} text={tag} />
            ))}
          </div>
        )}
      </Card.Heading>
      <Card.Description>
        <Text variant="bodySmall">{description || ''}</Text>
        {showIllustrations && imageUrl && <img className={styles.image} src={imageUrl} alt="" />}
        {!isApplicable && applicabilityDescription !== null && (
          <IconButton
            className={styles.applicableInfoButton}
            name="info-circle"
            tooltip={applicabilityDescription}
            data-testid={selectors.components.Transforms.applicabilityInfo}
          />
        )}
      </Card.Description>
    </Card>
  );
}
