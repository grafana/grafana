import { type ScopedVars } from '@grafana/data';
import { getTemplateSrv, useDataSourceInstanceListItem } from '@grafana/runtime';
import { type DataQuery, type DataSourceRef } from '@grafana/schema';
import { Icon } from '@grafana/ui';
import { DataSourceLogo } from 'app/features/datasources/components/picker/DataSourceLogo';

import { queryToActionItem } from '../../../actionItem';
import { PENDING_CARD_ID, QueryEditorType } from '../../../constants';
import {
  useActionsContext,
  useQueryEditorUIContext,
  useQueryRunnerContext,
  useQueryEditorTypeConfig,
} from '../../QueryEditorContext';
import { usePanelScopedVars } from '../../hooks/usePanelScopedVars';
import { getEditorType } from '../../utils';

import { CardTitle } from './CardTitle';
import { GhostSidebarCard } from './GhostSidebarCard';
import { SidebarCard } from './SidebarCard';

export const QueryCard = ({ query }: { query: DataQuery }) => {
  const editorType = getEditorType(query);
  const scopedVars = usePanelScopedVars();
  const {
    selectedQuery,
    setSelectedQuery,
    toggleQuerySelection,
    selectedQueryRefIds,
    multiSelectMode,
    pendingExpression,
    pendingSavedQuery,
  } = useQueryEditorUIContext();
  const { duplicateQuery, deleteQuery, toggleQueryHide } = useActionsContext();
  const { data } = useQueryRunnerContext();
  const typeConfig = useQueryEditorTypeConfig();

  const error = data?.errors?.find((e) => e.refId === query.refId)?.message;
  const isSelected = selectedQuery?.refId === query.refId;
  const isMultiSelected = multiSelectMode && selectedQueryRefIds.includes(query.refId);
  const isHidden = !!query.hide;

  const item = queryToActionItem(query, { error });

  return (
    <>
      <SidebarCard
        id={query.refId}
        name={query.refId}
        isSelected={isSelected}
        isMultiSelected={isMultiSelected}
        item={item}
        onSelect={() => setSelectedQuery(query)}
        onToggleMultiSelect={(modifiers) => toggleQuerySelection(query, modifiers)}
        onDelete={() => deleteQuery(query.refId)}
        onDuplicate={() => duplicateQuery(query.refId)}
        onToggleHide={() => toggleQueryHide(query.refId)}
      >
        {editorType === QueryEditorType.Query ? (
          <QueryDataSourceLogo
            key={dataSourceKey(query.datasource, scopedVars)}
            dsRef={query.datasource}
            scopedVars={scopedVars}
          />
        ) : (
          <Icon name={typeConfig[editorType].icon} color={typeConfig[editorType].color} size="sm" />
        )}
        <CardTitle title={query.refId} isHidden={isHidden} />
      </SidebarCard>
      {pendingExpression?.insertAfter === query.refId && (
        <GhostSidebarCard id={PENDING_CARD_ID.expression} type={QueryEditorType.Expression} />
      )}
      {pendingSavedQuery?.insertAfter === query.refId && (
        <GhostSidebarCard id={PENDING_CARD_ID.savedQuery} type={QueryEditorType.Query} />
      )}
    </>
  );
};

interface QueryDataSourceLogoProps {
  dsRef: DataSourceRef | null | undefined;
  scopedVars: ScopedVars;
}

// Keyed by the query's data source, so a switch starts a new lookup and shows the placeholder, not the previous logo
const QueryDataSourceLogo = ({ dsRef, scopedVars }: QueryDataSourceLogoProps) => {
  const { item } = useDataSourceInstanceListItem(dsRef, scopedVars);
  return <DataSourceLogo dataSource={item} size={14} />;
};

function dataSourceKey(dsRef: DataSourceRef | null | undefined, scopedVars: ScopedVars): string {
  // A variable ref points at another data source when the variable's value changes
  const uid = dsRef?.uid?.includes('$') ? getTemplateSrv().replace(dsRef.uid, scopedVars) : (dsRef?.uid ?? '');
  return `${dsRef?.type ?? ''}/${uid}`;
}
