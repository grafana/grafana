import { type MonacoEditor } from '@grafana/ui';

export interface JsonBracket {
  offset: number;
  depth: number;
  partner?: number;
}

/** Ignore braces inside JSON strings, including escaped quotes and backslashes. */
export function jsonBrackets(text: string): JsonBracket[] {
  if (text.length > 100_000) {
    return [];
  }
  const brackets: JsonBracket[] = [];
  const stack: Array<{ character: string; bracket: JsonBracket }> = [];
  let quoted = false;
  let escaped = false;
  for (let offset = 0; offset < text.length; offset++) {
    // Bound decoration work even for a small document containing thousands of empty arrays.
    if (brackets.length >= 2000) {
      return [];
    }
    const character = text[offset];
    if (quoted) {
      if (escaped) {
        escaped = false;
      } else if (character === '\\') {
        escaped = true;
      } else if (character === '"') {
        quoted = false;
      }
      continue;
    }
    if (character === '"') {
      quoted = true;
    } else if (character === '{' || character === '[') {
      const bracket = { offset, depth: stack.length };
      brackets.push(bracket);
      stack.push({ character, bracket });
    } else if (character === '}' || character === ']') {
      const opening = stack[stack.length - 1];
      if (opening && opening.character === (character === '}' ? '{' : '[')) {
        stack.pop();
        opening.bracket.partner = offset;
        brackets.push({ offset, depth: opening.bracket.depth, partner: opening.bracket.offset });
      }
    }
  }
  return brackets;
}

/** Monaco 0.34's JSON tokenizer omits the metadata required by its built-in bracket colorizer. */
export function highlightJsonBrackets(editor: MonacoEditor, colors: string[], activeClass: string): () => void {
  const decorations = editor.createDecorationsCollection();
  const activeDecorations = editor.createDecorationsCollection();
  let byOffset = new Map<number, JsonBracket>();
  const rangeAt = (offset: number) => {
    const position = editor.getModel()?.getPositionAt(offset);
    if (!position) {
      return { startLineNumber: 1, startColumn: 1, endLineNumber: 1, endColumn: 1 };
    }
    return {
      startLineNumber: position.lineNumber,
      startColumn: position.column,
      endLineNumber: position.lineNumber,
      endColumn: position.column + 1,
    };
  };
  const highlightActive = () => {
    const model = editor.getModel();
    const position = editor.getPosition();
    const offset = model && position ? model.getOffsetAt(position) : -1;
    const bracket = byOffset.get(offset) ?? byOffset.get(offset - 1);
    activeDecorations.set(
      bracket?.partner !== undefined
        ? [bracket.offset, bracket.partner].map((offset) => ({
            range: rangeAt(offset),
            options: { inlineClassName: activeClass },
          }))
        : []
    );
  };
  const update = () => {
    const brackets = jsonBrackets(editor.getValue());
    byOffset = new Map(brackets.map((bracket) => [bracket.offset, bracket]));
    decorations.set(
      brackets.map((bracket) => ({
        range: rangeAt(bracket.offset),
        options: { inlineClassName: colors[bracket.depth % colors.length] },
      }))
    );
    highlightActive();
  };
  const subscriptions = [
    editor.onDidChangeModelContent(update),
    editor.onDidChangeModel(update),
    editor.onDidChangeCursorPosition(highlightActive),
  ];
  let disposed = false;
  const dispose = () => {
    if (disposed) {
      return;
    }
    disposed = true;
    subscriptions.forEach((subscription) => subscription.dispose());
    decorations.clear();
    activeDecorations.clear();
  };
  subscriptions.push(editor.onDidDispose(dispose));
  update();
  return dispose;
}
