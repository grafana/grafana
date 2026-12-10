import ansicolor from 'ansicolor';
import { LosslessNumber, parse, stringify } from 'lossless-json';
import Prism, { type Grammar, type Token } from 'prismjs';

import {
  type DataFrame,
  dateTimeFormat,
  type Labels,
  LogLevel,
  type LogRowModel,
  type LogsSortOrder,
  systemDateFormats,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { type GetFieldLinksFn } from 'app/plugins/panel/logs/types';

import {
  checkLogsError,
  checkLogsFromTimeMachine,
  checkLogsSampled,
  escapeUnescapedString,
  sortLogRows,
} from '../../utils';
import { LOG_LINE_BODY_FIELD_NAME, OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME } from '../fieldSelector/logFields';
import { type FieldDef, getAllFields } from '../logParser';
import { classifyErrorAttributes } from '../otel/details';
import { identifyOTelLanguage, getOtelAttributesField } from '../otel/formats';

import { generateLogGrammar, generateTextMatchGrammar } from './grammar';
import { type LogLineVirtualization } from './virtualization';

const TRUNCATION_DEFAULT_LENGTH = 50000;
export const NEWLINES_REGEX = /(\r\n|\n|\r)/g;

export class LogListModel implements LogRowModel {
  collapsed: boolean | undefined = undefined;
  datasourceType: string | undefined;
  dataFrame: DataFrame;
  datasourceUid?: string;
  displayLevel: string;
  duplicates: number | undefined;
  entry: string;
  entryFieldIndex: number;
  hasAnsi: boolean;
  hasError: boolean;
  hasUnescapedContent: boolean;
  isFromTimeMachine: boolean;
  isSampled: boolean;
  labels: Labels;
  logLevel: LogLevel;
  otelLanguage?: string;
  raw: string;
  rowIndex: number;
  rowId?: string | undefined;
  searchWords: string[] | undefined;
  timestamp: string;
  timeFromNow: string;
  timeEpochMs: number;
  timeEpochNs: string;
  timeLocal: string;
  timeUtc: string;
  uid: string;
  readonly uniqueKey: string;
  uniqueLabels: Labels | undefined;
  uniqueLabelsExpanded = false;

  private _body: string | undefined = undefined;
  private _currentSearch: string | undefined = undefined;
  private _grammar?: Grammar;
  private _highlightedBody: string | undefined = undefined;
  private _highlightedLogAttributesTokens: Array<string | Token> | undefined = undefined;
  private _highlightTokens: Array<string | Token> | undefined = undefined;
  private _escapeUnescapedString = false;
  private _errorAttributePresence: LogErrorAttributePresence | undefined = undefined;
  private _fields: FieldDef[] | undefined = undefined;
  private _getFieldLinks: GetFieldLinksFn | undefined = undefined;
  private _prettifyJSON: boolean;
  private _virtualization?: LogLineVirtualization;
  private _wrapLogMessage: boolean;
  private _json = false;

  constructor(
    log: LogRowModel,
    {
      escape,
      getFieldLinks,
      grammar,
      otelLogsFormattingEnabled = false,
      prettifyJSON,
      timeMachineLogsEnabled = false,
      timeZone,
      virtualization,
      wrapLogMessage,
    }: PreProcessLogOptions,
    // Position of this row within the array being processed.
    index: number
  ) {
    // LogRowModel
    this.datasourceType = log.datasourceType;
    this.dataFrame = log.dataFrame;
    this.datasourceUid = log.datasourceUid;
    this.duplicates = log.duplicates;
    this.entry = log.entry;
    this.entryFieldIndex = log.entryFieldIndex;
    this.hasAnsi = log.hasAnsi;
    this.hasError = !!checkLogsError(log);
    this.hasUnescapedContent = log.hasUnescapedContent;
    this.isFromTimeMachine = timeMachineLogsEnabled && !!checkLogsFromTimeMachine(log);
    this.isSampled = !this.isFromTimeMachine && !!checkLogsSampled(log);
    this.labels = log.labels;
    this.logLevel = log.logLevel;
    this.otelLanguage = identifyOTelLanguage(log);
    this.rowIndex = log.rowIndex;
    this.rowId = log.rowId;
    this.searchWords = log.searchWords;
    this.timeFromNow = log.timeFromNow;
    this.timeEpochMs = log.timeEpochMs;
    this.timeEpochNs = log.timeEpochNs;
    this.timeLocal = log.timeLocal;
    this.timeUtc = log.timeUtc;
    this.uid = log.uid;
    // log.uid is not guaranteed unique, which causes troubles with virtualization. To that end, we create a truly unique
    // identifier, while leaving the data source identifier unmodified
    this.uniqueKey = `${log.uid}#${index}`;
    this.uniqueLabels = log.uniqueLabels;

    // LogListModel
    this.displayLevel = logLevelToDisplayLevel(log.logLevel);
    this._getFieldLinks = getFieldLinks;
    this._grammar = grammar;
    this._prettifyJSON = Boolean(prettifyJSON);
    this.timestamp = dateTimeFormat(log.timeEpochMs, {
      timeZone,
      // YYYY-MM-DD HH:mm:ss.SSS
      format: systemDateFormats.fullDateMS,
    });
    this._virtualization = virtualization;
    this._wrapLogMessage = wrapLogMessage;

    if (escape && log.hasUnescapedContent) {
      this._escapeUnescapedString = true;
    }
    this.raw = log.raw;

    if (otelLogsFormattingEnabled && this.otelLanguage) {
      this.labels[OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME] = getOtelAttributesField(this, wrapLogMessage);
    }
  }

  clone({ prettifyJSON }: { prettifyJSON?: boolean } = {}) {
    const clone = Object.assign(Object.create(Object.getPrototypeOf(this)), this);
    // Unless this function is required outside of <LogLineDetailsLog />, we create a wrapped clone, so new lines are not stripped.
    if (prettifyJSON !== undefined) {
      clone._prettifyJSON = prettifyJSON;
    }
    clone._wrapLogMessage = true;
    clone._body = undefined;
    clone._highlightTokens = undefined;
    clone.collapsed = false;
    return clone;
  }

  get body(): string {
    if (this._body === undefined) {
      let raw = this.raw;
      try {
        const parsed = parse(raw, undefined, {
          onDuplicateKey: ({ newValue }) => newValue,
        });
        if (typeof parsed === 'object' && parsed !== null && !(parsed instanceof LosslessNumber)) {
          this._json = true;
        }
        const reStringified = this._wrapLogMessage && this._prettifyJSON ? stringify(parsed, undefined, 2) : this.raw;
        if (reStringified) {
          raw = reStringified;
        }
      } catch (error) {}

      // always escape for literal \n, \t, \r sequences so "Escape newlines" works for all log types.
      if (this._escapeUnescapedString) {
        raw = escapeUnescapedString(raw);
      }
      this._body = this.collapsed
        ? raw.substring(0, this._virtualization?.getTruncationLength(null) ?? TRUNCATION_DEFAULT_LENGTH)
        : raw;
      if (!this._wrapLogMessage) {
        this._body = this._body.replace(NEWLINES_REGEX, '');
      }
    }
    return this._body;
  }

  get errorMessage(): string | undefined {
    return checkLogsError(this);
  }

  get hasErrorAttributes(): boolean {
    const { hasErrorFields, hasStacktrace } = this.errorAttributePresence;
    return hasErrorFields || hasStacktrace;
  }

  get hasStacktrace(): boolean {
    return this.errorAttributePresence.hasStacktrace;
  }

  private get errorAttributePresence(): LogErrorAttributePresence {
    if (this._errorAttributePresence === undefined) {
      this._errorAttributePresence = getLogErrorAttributePresence(this);
    }
    return this._errorAttributePresence;
  }

  get fields(): FieldDef[] {
    if (this._fields === undefined) {
      this._fields = getAllFields(this, this._getFieldLinks);
    }
    return this._fields;
  }

  get highlightedBody() {
    if (this._highlightedBody === undefined) {
      // Body is accessed first to trigger the getter code before generateLogGrammar()
      const body = this.body;
      this._grammar = this._grammar ?? generateLogGrammar(this);
      const extraGrammar = generateTextMatchGrammar(this.searchWords, this._currentSearch);
      this._highlightedBody = Prism.highlight(body, { ...extraGrammar, ...this._grammar }, 'logs');
    }
    return this._highlightedBody;
  }

  get highlightedBodyTokens() {
    if (this._highlightTokens === undefined) {
      // Body is accessed first to trigger the getter code before generateLogGrammar()
      const body = this.body;
      this._grammar = this._grammar ?? generateLogGrammar(this);
      const extraGrammar = generateTextMatchGrammar(this.searchWords, this._currentSearch);
      this._highlightTokens = Prism.tokenize(body, { ...extraGrammar, ...this._grammar });
    }
    return this._highlightTokens;
  }

  get highlightedLogAttributesTokens() {
    if (this._highlightedLogAttributesTokens === undefined) {
      const attributes = this.labels[OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME] ?? '';
      if (!attributes) {
        return [];
      }
      this._grammar = this._grammar ?? generateLogGrammar(this);
      const extraGrammar = generateTextMatchGrammar(this.searchWords, this._currentSearch);
      this._highlightedLogAttributesTokens = Prism.tokenize(attributes, { ...extraGrammar, ...this._grammar });
    }
    return this._highlightedLogAttributesTokens;
  }

  get isJSON() {
    return this._json;
  }

  get sampledMessage(): string | undefined {
    return checkLogsSampled(this);
  }

  get timeMachineMessage(): string | undefined {
    return checkLogsFromTimeMachine(this);
  }

  get timestampNs(): string {
    let suffix = this.timeEpochNs.substring(this.timeEpochMs.toString().length);
    return this.timestamp + suffix;
  }

  getDisplayedFieldValue(fieldName: string, stripAnsi = false): string {
    if (fieldName === LOG_LINE_BODY_FIELD_NAME) {
      return stripAnsi ? ansicolor.strip(this.body) : this.body;
    }
    let fieldValue = '';
    if (this.labels[fieldName] != null) {
      fieldValue = this.labels[fieldName];
    } else {
      const field = this.fields.find((field) => {
        return field.keys[0] === fieldName;
      });

      fieldValue = field ? field.values.toString() : '';
    }
    if (!this._wrapLogMessage) {
      return fieldValue.replace(NEWLINES_REGEX, '');
    }
    return fieldValue;
  }

  updateCollapsedState(displayedFields: string[], container: HTMLDivElement | null) {
    const line =
      displayedFields.length > 0
        ? displayedFields.map((field) => this.getDisplayedFieldValue(field, true)).join('')
        : this.body;

    // Length truncation
    let collapsed =
      line.length >= (this._virtualization?.getTruncationLength(container) ?? TRUNCATION_DEFAULT_LENGTH)
        ? true
        : undefined;

    // Newlines truncation
    if (!collapsed && this._virtualization) {
      const truncationLimit = this._virtualization.getTruncationLineCount();
      collapsed = countNewLines(line, truncationLimit) >= truncationLimit ? true : collapsed;
    }

    if (this.collapsed === undefined || collapsed === undefined) {
      this.collapsed = collapsed;
      this._body = undefined;
      this._highlightTokens = undefined;
    }
  }

  setCollapsedState(collapsed: boolean) {
    if (this.collapsed !== collapsed) {
      this._body = undefined;
      this._highlightTokens = undefined;
    }
    this.collapsed = collapsed;
  }

  setCurrentSearch(search: string | undefined) {
    this._currentSearch = search;
    this._highlightTokens = undefined;
    this._highlightedLogAttributesTokens = undefined;
  }
}

export interface PreProcessOptions {
  escape: boolean;
  getFieldLinks?: GetFieldLinksFn;
  otelLogsFormattingEnabled?: boolean;
  order: LogsSortOrder;
  prettifyJSON?: boolean;
  timeMachineLogsEnabled?: boolean;
  timeZone: string;
  virtualization?: LogLineVirtualization;
  wrapLogMessage: boolean;
}

export const preProcessLogs = (
  logs: LogRowModel[],
  {
    escape,
    getFieldLinks,
    otelLogsFormattingEnabled,
    order,
    prettifyJSON,
    timeMachineLogsEnabled,
    timeZone,
    virtualization,
    wrapLogMessage,
  }: PreProcessOptions,
  grammar?: Grammar
): LogListModel[] => {
  const orderedLogs = sortLogRows(logs, order);
  return orderedLogs.map((log, index) =>
    preProcessLog(
      log,
      {
        escape,
        getFieldLinks,
        grammar,
        otelLogsFormattingEnabled,
        prettifyJSON,
        timeMachineLogsEnabled,
        timeZone,
        virtualization,
        wrapLogMessage,
      },
      index
    )
  );
};

interface PreProcessLogOptions {
  escape: boolean;
  getFieldLinks?: GetFieldLinksFn;
  grammar?: Grammar;
  otelLogsFormattingEnabled?: boolean;
  prettifyJSON?: boolean;
  timeMachineLogsEnabled?: boolean;
  timeZone: string;
  virtualization?: LogLineVirtualization;
  wrapLogMessage: boolean;
}
const preProcessLog = (log: LogRowModel, options: PreProcessLogOptions, index: number): LogListModel => {
  return new LogListModel(log, options, index);
};

export function logLevelToDisplayLevel(level = '') {
  switch (level) {
    case LogLevel.critical:
      return 'crit';
    case LogLevel.warning:
      return 'warn';
    case LogLevel.unknown:
      return 'unk';
    default:
      return level;
  }
}

function countNewLines(log: string, limit = Infinity) {
  let count = 0;
  for (let i = 0; i < log.length; ++i) {
    // No need to iterate further
    if (count > limit) {
      return count;
    }
    if (log[i] === '\n') {
      count += 1;
    } else if (log[i] === '\r') {
      count += 1;
      // skip LF in CRLF
      if (log[i] === '\n') {
        i += 1;
      }
    }
  }
  return count;
}

interface LogErrorAttributePresence {
  hasErrorFields: boolean;
  hasStacktrace: boolean;
}

function getLogErrorAttributePresence(log: LogRowModel): LogErrorAttributePresence {
  const labelKeys = Object.keys(log.labels).filter((key) => key !== OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME);
  const classifiedLabels = classifyErrorAttributes(labelKeys, (key) => key);
  const classifiedFields = classifyErrorAttributes(getAllFields(log), (field) => field.keys[0] ?? '');

  return {
    hasErrorFields: classifiedLabels.messages.length > 0 || classifiedFields.messages.length > 0,
    hasStacktrace: classifiedLabels.stacktraces.length > 0 || classifiedFields.stacktraces.length > 0,
  };
}

export function logHasErrorAttributes(log: LogRowModel): boolean {
  const { hasErrorFields, hasStacktrace } = getLogErrorAttributePresence(log);
  return hasErrorFields || hasStacktrace;
}

export function getLevelsFromLogs(logs: LogListModel[]) {
  const levels = new Set<LogLevel>();
  for (const log of logs) {
    levels.add(log.logLevel);
  }
  return Array.from(levels).filter((level) => level != null);
}

export function getNormalizedFieldName(field: string) {
  if (field === LOG_LINE_BODY_FIELD_NAME) {
    return t('logs.log-line-details.log-line-field', 'Log line');
  } else if (field === OTEL_LOG_LINE_ATTRIBUTES_FIELD_NAME) {
    return t('logs.log-line-details.log-attributes-field', 'Log attributes');
  }
  return field;
}
