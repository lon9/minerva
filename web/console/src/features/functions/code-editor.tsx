import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { javascript } from "@codemirror/lang-javascript";
import { python } from "@codemirror/lang-python";
import {
  bracketMatching,
  defaultHighlightStyle,
  indentOnInput,
  StreamLanguage,
  syntaxHighlighting,
} from "@codemirror/language";
import { go } from "@codemirror/legacy-modes/mode/go";
import { json } from "@codemirror/legacy-modes/mode/javascript";
import { EditorState, type Extension } from "@codemirror/state";
import { EditorView, keymap, lineNumbers } from "@codemirror/view";
import React, { useEffect, useRef } from "react";

interface CodeEditorProps {
  value: string;
  onChange: (value: string) => void;
  // The file path picks the language; the editor is re-created when it changes.
  path: string;
  ariaLabel: string;
}

function languageFor(path: string): Extension[] {
  const extension = path.slice(path.lastIndexOf(".") + 1).toLowerCase();
  switch (extension) {
    case "js":
    case "mjs":
    case "cjs":
      return [javascript()];
    case "py":
      return [python()];
    case "go":
      return [StreamLanguage.define(go)];
    case "json":
      return [StreamLanguage.define(json)];
    default:
      return [];
  }
}

const theme = EditorView.theme({
  "&": { height: "20rem", fontSize: "13px", border: "1px solid var(--color-input, #ccc)", borderRadius: "0.25rem" },
  ".cm-scroller": { overflow: "auto", fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace" },
});

// A thin CodeMirror 6 wrapper. The document is plain text: the function's code
// is user input and is never interpreted as HTML (ADR-0114).
export default function CodeEditor({ value, onChange, path, ariaLabel }: CodeEditorProps): React.ReactElement {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const latestValue = useRef(value);
  const latestOnChange = useRef(onChange);

  useEffect(() => {
    latestValue.current = value;
    latestOnChange.current = onChange;
  });

  useEffect(() => {
    if (!host.current) return;
    const editor = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: latestValue.current,
        extensions: [
          lineNumbers(),
          history(),
          indentOnInput(),
          bracketMatching(),
          syntaxHighlighting(defaultHighlightStyle),
          keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
          languageFor(path),
          theme,
          EditorView.contentAttributes.of({ "aria-label": ariaLabel }),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) latestOnChange.current(update.state.doc.toString());
          }),
        ],
      }),
    });
    view.current = editor;
    return () => {
      editor.destroy();
      view.current = null;
    };
  }, [path, ariaLabel]);

  // An outside change (another file selected, starter files loaded) replaces the document.
  useEffect(() => {
    const editor = view.current;
    if (editor && editor.state.doc.toString() !== value) {
      editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: value } });
    }
  }, [value]);

  return <div ref={host} />;
}
