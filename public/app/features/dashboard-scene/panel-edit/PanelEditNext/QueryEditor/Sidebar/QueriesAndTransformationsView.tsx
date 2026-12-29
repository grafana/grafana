import { useCallback, useState } from 'react';

import { t } from '@grafana/i18n';
import { type DataQuery } from '@grafana/schema';

import { PENDING_CARD_ID, QueryEditorType } from '../../constants';
import {
  usePanelContext,
  useQueryEditorTypeConfig,
  useQueryEditorUIContext,
  useQueryRunnerContext,
} from '../QueryEditorContext';
import { type Transformation } from '../types';
import { getEditorType } from '../utils';

import { GhostSidebarCard } from './Cards/GhostSidebarCard';
import { QueryCard } from './Cards/QueryCard';
import { SystemTransformationCards } from './Cards/SystemTransformationCards';
import { TransformationCard } from './Cards/TransformationCard';
import { CollapsableSection } from './CollapsableSection';
import { DraggableList } from './DraggableList/DraggableList';
import { useSidebarDragAndDrop } from './DraggableList/useSidebarDragAndDrop';
import { SectionEmptyState } from './SectionEmptyState';
import { QueriesHeaderAddButton, TransformationsHeaderAddButton } from './SectionHeaderAddButton';

export function QueriesAndTransformationsView() {
  const { queries } = useQueryRunnerContext();
  const { transformations, systemTransformations } = usePanelContext();
  const { pendingExpression, pendingSavedQuery, pendingTransformation, multiSelectMode } = useQueryEditorUIContext();
  const { onQueryDragEnd, onTransformationDragEnd } = useSidebarDragAndDrop();
  const typeConfig = useQueryEditorTypeConfig();

  const getQueryLabel = (query: DataQuery) =>
    t('query-editor-next.sidebar.drag-item-label', '{{type}} {{name}}', {
      type: typeConfig[getEditorType(query)].getLabel(),
      name: query.refId,
    });
  const getTransformationLabel = (transformation: Transformation) =>
    t('query-editor-next.sidebar.drag-item-label', '{{type}} {{name}}', {
      type: typeConfig[QueryEditorType.Transformation].getLabel(),
      name: transformation.registryItem?.name || transformation.transformConfig.id,
    });

  const [queriesOpen, setQueriesOpen] = useState(true);
  const [transformationsOpen, setTransformationsOpen] = useState(true);

  const expandQueries = useCallback(() => setQueriesOpen(true), []);
  const expandTransformations = useCallback(() => setTransformationsOpen(true), []);

  // A pending card renders a ghost placeholder in the section, so the section isn't truly empty
  // while one is being added.
  const showExpressionGhost = !!pendingExpression && !pendingExpression.insertAfter;
  const showSavedQueryGhost = !!pendingSavedQuery && !pendingSavedQuery.insertAfter;
  const showTransformationGhost = !!pendingTransformation && !pendingTransformation.insertAfter;

  // Only surface the per-section placeholders when the whole panel is empty. Showing "No
  // transformations yet" on every panel that simply hasn't added a transformation (the common
  // case) would be noise.
  const isPanelEmpty = queries.length === 0 && transformations.length === 0;
  const showQueriesEmptyState = isPanelEmpty && !showExpressionGhost && !showSavedQueryGhost;

  const hasSystemTransformations = systemTransformations.prepend.length > 0 || systemTransformations.append.length > 0;
  const showTransformationsEmptyState = isPanelEmpty && !showTransformationGhost && !hasSystemTransformations;

  return (
    <>
      <CollapsableSection
        label={t('query-editor-next.sidebar.queries-expressions', 'Queries & Expressions')}
        isOpen={queriesOpen}
        onToggle={setQueriesOpen}
        headerAction={<QueriesHeaderAddButton onAddQuery={expandQueries} onAddTransformation={expandTransformations} />}
      >
        {queries.length > 0 && (
          <DraggableList
            isDragDisabled={multiSelectMode}
            droppableId="query-sidebar-queries"
            items={queries}
            keyExtractor={(query) => query.refId}
            getItemLabel={getQueryLabel}
            renderItem={(query) => <QueryCard query={query} />}
            onDragEnd={onQueryDragEnd}
          />
        )}
        {showExpressionGhost && <GhostSidebarCard id={PENDING_CARD_ID.expression} type={QueryEditorType.Expression} />}
        {showSavedQueryGhost && <GhostSidebarCard id={PENDING_CARD_ID.savedQuery} type={QueryEditorType.Query} />}
        {showQueriesEmptyState && (
          <SectionEmptyState message={t('query-editor-next.sidebar.queries-empty', 'No queries or expressions')} />
        )}
      </CollapsableSection>
      <CollapsableSection
        label={t('query-editor-next.sidebar.transformations', 'Transformations')}
        isOpen={transformationsOpen}
        onToggle={setTransformationsOpen}
        headerAction={<TransformationsHeaderAddButton onAdd={expandTransformations} />}
      >
        <SystemTransformationCards transformations={systemTransformations.prepend} position="prepend" />
        {transformations.length > 0 && (
          <DraggableList
            isDragDisabled={multiSelectMode}
            droppableId="query-sidebar-transformations"
            items={transformations}
            keyExtractor={(t) => t.transformId}
            getItemLabel={getTransformationLabel}
            renderItem={(t) => <TransformationCard transformation={t} />}
            onDragEnd={onTransformationDragEnd}
          />
        )}
        {showTransformationGhost && (
          <GhostSidebarCard id={PENDING_CARD_ID.transformation} type={QueryEditorType.Transformation} />
        )}
        <SystemTransformationCards transformations={systemTransformations.append} position="append" />
        {showTransformationsEmptyState && (
          <SectionEmptyState message={t('query-editor-next.sidebar.transformations-empty', 'No transformations')} />
        )}
      </CollapsableSection>
    </>
  );
}
