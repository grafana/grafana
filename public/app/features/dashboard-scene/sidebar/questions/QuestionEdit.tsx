import { type FormEvent, useId, useMemo, useRef } from 'react';

import { t } from '@grafana/i18n';
import { SceneObjectBase, type SceneObjectRef, type SceneObjectState } from '@grafana/scenes';
import { Field, Input, Switch, TextArea } from '@grafana/ui';
import { appEvents } from 'app/core/app_events';
import { OptionsPaneCategoryDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneCategoryDescriptor';
import { OptionsPaneItemDescriptor } from 'app/features/dashboard/components/PanelEditor/OptionsPaneItemDescriptor';
import { ShowConfirmModalEvent } from 'app/types/events';

import { type SceneQuestion } from '../../questions/types';
import {
  getQuestionLabel,
  getQuestionSelectionId,
  isInControlsMenu,
  withQuestionPlacement,
} from '../../questions/utils';
import { useSidebarInputAutoFocus } from '../../scene/layouts-shared/utils';
import {
  type EditableDashboardElement,
  type EditableDashboardElementInfo,
} from '../../scene/types/EditableDashboardElement';
import { DashboardInteractions } from '../../utils/interactions';
import { getDashboardSceneFor } from '../../utils/utils';

import { QuestionPanelsPicker } from './QuestionPanelsPicker';
import { questionActions } from './actions';
import { type QuestionsOwner, type QuestionsOwnerKind } from './types';

interface QuestionEditState extends SceneObjectState {
  ownerRef: SceneObjectRef<QuestionsOwner>;
  ownerKind: QuestionsOwnerKind;
  questionIndex: number;
}

/**
 * One question being edited in the sidebar, like a dashboard link. It isn't part of the scene graph: the
 * question lives in its owner's `questions`, at `questionIndex`.
 */
export class QuestionEdit extends SceneObjectBase<QuestionEditState> implements EditableDashboardElement {
  public readonly isEditableDashboardElement = true;

  public getEditableElementInfo(): EditableDashboardElementInfo {
    return {
      typeName: t('dashboard.sidebar.elements.question', 'Question'),
      icon: 'ai-sparkle',
      instanceName: this.getName(),
    };
  }

  public useSidebarOptions(isNewElement: boolean): OptionsPaneCategoryDescriptor[] {
    return useQuestionOptions.call(this, isNewElement);
  }

  /** Called from the sidebar header. */
  public onDuplicate() {
    duplicateQuestion(this.getOwner(), this.state.ownerKind, this.state.questionIndex);
    DashboardInteractions.trackQuestionAction('duplicate', this.state.ownerKind, 'edit_pane');
  }

  public onConfirmDelete() {
    const name = this.getName();
    appEvents.publish(
      new ShowConfirmModalEvent({
        title: t('dashboard-scene.question-edit.delete-title', 'Delete question'),
        text: t('dashboard-scene.question-edit.delete-text', 'Are you sure you want to delete: {{name}}?', {
          name,
        }),
        yesText: t('dashboard-scene.question-edit.delete-confirm', 'Delete question'),
        onConfirm: () => this.onDelete(),
      })
    );
  }

  public onDelete() {
    const owner = this.getOwner();
    const { ownerKind, questionIndex } = this.state;
    const { sidebar } = getDashboardSceneFor(owner).state;
    const selectionId = getQuestionSelectionId(owner, ownerKind, questionIndex);
    const wasOpen = sidebar.state.selectionContext.selected.some(({ id }) => id === selectionId);

    if (questionIndex >= 0 && questionIndex < (owner.state.questions ?? []).length) {
      questionActions.remove({ owner, index: questionIndex });
    }
    // The options already open for the owner, where the list deletes from, stay as they are: selecting the owner
    // again would deselect it and close them.
    if (wasOpen) {
      sidebar.selectObject(owner);
    }
  }

  private getOwner(): QuestionsOwner {
    return this.state.ownerRef.resolve();
  }

  private getQuestion(): SceneQuestion | undefined {
    return this.getOwner().state.questions?.[this.state.questionIndex];
  }

  private getName(): string {
    const question = this.getQuestion();
    return (question && getQuestionLabel(question)) || t('dashboard.sidebar.questions.new-question', 'New question');
  }
}

function createQuestionEdit(owner: QuestionsOwner, ownerKind: QuestionsOwnerKind, questionIndex: number): QuestionEdit {
  return new QuestionEdit({
    ownerRef: owner.getRef(),
    ownerKind,
    questionIndex,
    key: getQuestionSelectionId(owner, ownerKind, questionIndex),
  });
}

/**
 * Selects a question to edit in the sidebar. With `openSidebar`, also opens the sidebar if it is closed, as for a
 * question edited from its control on the dashboard. The options list doesn't need to: it is inside the open sidebar.
 */
export function openEditQuestionPane(
  owner: QuestionsOwner,
  ownerKind: QuestionsOwnerKind,
  questionIndex: number,
  openSidebar = false
) {
  const element = createQuestionEdit(owner, ownerKind, questionIndex);
  const { sidebar } = getDashboardSceneFor(owner).state;
  if (openSidebar) {
    sidebar.openElementSettings(element);
  } else {
    sidebar.selectObject(element, { force: true, multi: false });
  }
}

/** Adds an empty question and opens it, with the question field focused. */
export function openAddQuestionPane(owner: QuestionsOwner, ownerKind: QuestionsOwnerKind) {
  const questionIndex = (owner.state.questions ?? []).length;
  const element = createQuestionEdit(owner, ownerKind, questionIndex);
  questionActions.add({ owner, question: { text: '' }, addedObject: element });
  // Selecting the new question doesn't open a closed sidebar, which only explicit actions open.
  getDashboardSceneFor(owner).state.sidebar.openElementSettings(element);
}

export function duplicateQuestion(owner: QuestionsOwner, ownerKind: QuestionsOwnerKind, questionIndex: number) {
  const questions = owner.state.questions ?? [];
  const question = questions[questionIndex];
  if (!question) {
    return;
  }

  // Viewers tell the copy apart by its label. The question run stays the same, unless it is the label.
  const copy = question.title?.trim()
    ? { ...question, title: `${question.title} - Copy` }
    : { ...question, text: `${question.text} - Copy` };
  questionActions.add({
    owner,
    question: copy,
    addedObject: createQuestionEdit(owner, ownerKind, questions.length),
  });
  openEditQuestionPane(owner, ownerKind, questions.length);
}

function useQuestionOptions(this: QuestionEdit, isNewElement: boolean): OptionsPaneCategoryDescriptor[] {
  const questionEdit = this;
  const categoryId = useId();
  const textId = useId();
  const titleId = useId();
  const sourcesId = useId();
  const placementId = useId();

  return useMemo(() => {
    const category = new OptionsPaneCategoryDescriptor({ title: '', id: categoryId })
      .addItem(
        new OptionsPaneItemDescriptor({
          title: '',
          id: textId,
          render: () => <QuestionTextInput questionEdit={questionEdit} autoFocus={isNewElement} />,
        })
      )
      .addItem(
        new OptionsPaneItemDescriptor({
          title: '',
          id: titleId,
          render: () => <QuestionTitleInput questionEdit={questionEdit} />,
        })
      )
      .addItem(
        new OptionsPaneItemDescriptor({
          title: '',
          id: sourcesId,
          render: () => <QuestionSourcesField questionEdit={questionEdit} />,
        })
      );

    // Only the dashboard has a controls menu to show a question in.
    if (questionEdit.state.ownerKind === 'dashboard') {
      category.addItem(
        new OptionsPaneItemDescriptor({
          title: t('dashboard.sidebar.questions.show-in-controls-menu', 'Show in controls menu'),
          id: placementId,
          render: (descriptor) => <QuestionPlacementSwitch questionEdit={questionEdit} id={descriptor.props.id} />,
        })
      );
    }

    return [category];
  }, [categoryId, textId, titleId, sourcesId, placementId, questionEdit, isNewElement]);
}

/** Shows a dashboard's question in its controls menu, instead of above its panels. Each change is one undoable edit. */
export function QuestionPlacementSwitch({ questionEdit, id }: { questionEdit: QuestionEdit; id?: string }) {
  const { ownerRef, questionIndex } = questionEdit.useState();
  const owner = ownerRef.resolve();
  const { questions } = owner.useState();
  const question = questions?.[questionIndex];

  if (!question) {
    return null;
  }

  return (
    <Switch
      id={id}
      value={isInControlsMenu(question)}
      onChange={(event) =>
        questionActions.update({
          owner,
          index: questionIndex,
          previous: question,
          next: withQuestionPlacement(question, event.currentTarget.checked),
        })
      }
    />
  );
}

const SOURCES_DESCRIPTIONS: Record<QuestionsOwnerKind, () => string> = {
  dashboard: () =>
    t(
      'dashboard.sidebar.questions.sources.description-dashboard',
      'With none picked, the question is answered from every panel on this dashboard.'
    ),
  row: () =>
    t(
      'dashboard.sidebar.questions.sources.description-row',
      'With none picked, the question is answered from every panel in this row.'
    ),
  tab: () =>
    t(
      'dashboard.sidebar.questions.sources.description-tab',
      'With none picked, the question is answered from every panel in this tab.'
    ),
};

/** Picks the panels a question is answered from. Each change is one undoable edit. */
export function QuestionSourcesField({ questionEdit }: { questionEdit: QuestionEdit }) {
  const { ownerRef, ownerKind, questionIndex } = questionEdit.useState();
  const owner = ownerRef.resolve();
  const { questions } = owner.useState();
  const question = questions?.[questionIndex];

  if (!question) {
    return null;
  }

  const onChange = (panelIds: number[]) => {
    const { sources: _, ...rest } = question;
    questionActions.update({
      owner,
      index: questionIndex,
      previous: question,
      next: panelIds.length ? { ...rest, sources: panelIds.map((panelId) => ({ panelId })) } : rest,
    });
    DashboardInteractions.questionSettingChanged({
      item: 'change_question_sources',
      sources_count: panelIds.length,
      scope: ownerKind,
      source: 'edit_pane',
    });
  };

  return (
    <Field
      label={t('dashboard.sidebar.questions.sources.label', 'Source panels')}
      description={SOURCES_DESCRIPTIONS[ownerKind]()}
      noMargin
    >
      <QuestionPanelsPicker
        dashboard={getDashboardSceneFor(owner)}
        value={(question.sources ?? []).map((source) => source.panelId)}
        onChange={onChange}
      />
    </Field>
  );
}

const QUESTION_DESCRIPTIONS: Record<QuestionsOwnerKind, () => string> = {
  dashboard: () => t('dashboard.sidebar.questions.description-dashboard', 'Viewers can ask it about this dashboard.'),
  row: () => t('dashboard.sidebar.questions.description-row', 'Viewers can ask it about the panels in this row.'),
  tab: () => t('dashboard.sidebar.questions.description-tab', 'Viewers can ask it about the panels in this tab.'),
};

type QuestionStringProp = 'text' | 'title';

/** `question` with `prop` set to `value`. An empty title is left out, so the question shows instead. */
function withQuestionProp(question: SceneQuestion, prop: QuestionStringProp, value: string): SceneQuestion {
  if (prop === 'title' && !value) {
    const { title: _, ...rest } = question;
    return rest;
  }
  return { ...question, [prop]: value };
}

/**
 * Edits one of a question's texts: changes it as the author types, and records one undoable change when the field
 * loses focus. Undefined once the question is removed.
 */
function useQuestionStringProp(questionEdit: QuestionEdit, prop: QuestionStringProp) {
  const { ownerRef, ownerKind, questionIndex } = questionEdit.useState();
  const owner = ownerRef.resolve();
  const { questions } = owner.useState();
  const question = questions?.[questionIndex];
  const valueOnFocus = useRef(question?.[prop] ?? '');

  if (!question) {
    return undefined;
  }

  return {
    ownerKind,
    value: question[prop] ?? '',
    onFocus: () => {
      valueOnFocus.current = question[prop] ?? '';
    },
    onChange: (event: FormEvent<HTMLInputElement | HTMLTextAreaElement>) => {
      const questions = [...(owner.state.questions ?? [])];
      questions[questionIndex] = withQuestionProp(question, prop, event.currentTarget.value);
      owner.setState({ questions });
    },
    onBlur: () => {
      if (valueOnFocus.current !== (question[prop] ?? '')) {
        questionActions.update({
          owner,
          index: questionIndex,
          previous: withQuestionProp(question, prop, valueOnFocus.current),
          next: question,
        });
        DashboardInteractions.questionSettingChanged(
          prop === 'text'
            ? { item: 'change_question_text', scope: ownerKind, source: 'edit_pane' }
            : {
                item: 'change_question_title',
                has_title: Boolean(question.title?.trim()),
                scope: ownerKind,
                source: 'edit_pane',
              }
        );
      }
    },
  };
}

/** The question that is run. It can run long, since viewers see its title when it has one. */
export function QuestionTextInput({ questionEdit, autoFocus }: { questionEdit: QuestionEdit; autoFocus?: boolean }) {
  const editing = useQuestionStringProp(questionEdit, 'text');
  const ref = useSidebarInputAutoFocus<HTMLTextAreaElement>({ autoFocus });
  const id = useId();

  if (!editing) {
    return null;
  }

  const { ownerKind, ...field } = editing;

  return (
    <Field
      label={t('dashboard.sidebar.questions.question', 'Question')}
      description={QUESTION_DESCRIPTIONS[ownerKind]()}
      noMargin
    >
      <TextArea
        id={id}
        ref={ref}
        rows={3}
        placeholder={t('dashboard.sidebar.questions.placeholder', 'What changed since the previous period?')}
        {...field}
      />
    </Field>
  );
}

/** A short title viewers see on the dashboard instead of the question. */
export function QuestionTitleInput({ questionEdit }: { questionEdit: QuestionEdit }) {
  const editing = useQuestionStringProp(questionEdit, 'title');
  const id = useId();

  if (!editing) {
    return null;
  }

  const { ownerKind: _, ...field } = editing;

  return (
    <Field
      label={t('dashboard.sidebar.questions.question-title', 'Title')}
      description={t(
        'dashboard.sidebar.questions.question-title-description',
        'Viewers see it on the dashboard instead of the question. Leave it empty to show the question.'
      )}
      noMargin
    >
      <Input
        id={id}
        placeholder={t('dashboard.sidebar.questions.question-title-placeholder', 'What changed?')}
        {...field}
      />
    </Field>
  );
}
