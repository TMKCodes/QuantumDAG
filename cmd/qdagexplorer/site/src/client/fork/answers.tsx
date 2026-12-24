import { createContext, ReactNode, useCallback, useContext, useEffect, useMemo, useState } from "react";
import { Answers, complete, Form } from "./fork";

interface AnswersContext {
  form: Form;
  /** False until the answers from before a reload are back. */
  ready: boolean;
  answer: (field: keyof Form, value: string) => void;
  /** Brings a field's suggestion back. */
  forget: (field: keyof Form) => void;
  clear: () => void;
}

const storageKey = 'fork-answers';
const context = createContext<AnswersContext | null>(null);

/** Keeps the answers while the visitor moves between the steps, and in the browser tab over a reload. */
export function AnswersProvider({ children }: { children: ReactNode }) {
  const [answers, setAnswers] = useState<Answers>({});
  const [ready, setReady] = useState(false);

  // After the first render, which has to match the server's.
  useEffect(() => {
    try {
      const stored = JSON.parse(sessionStorage.getItem(storageKey) ?? '{}');
      // What was typed before the page was ready is newer.
      setAnswers((current) => ({ ...stored, ...current }));
    } catch {
      // Storage can be blocked. The answers then last until a reload.
    }
    setReady(true);
  }, []);
  useEffect(() => {
    if (!ready) return;
    try {
      sessionStorage.setItem(storageKey, JSON.stringify(answers));
    } catch {
      // As above.
    }
  }, [answers, ready]);

  const answer = useCallback((field: keyof Form, value: string) => setAnswers((current) => ({ ...current, [field]: value })), []);
  const forget = useCallback((field: keyof Form) => setAnswers(({ [field]: _, ...others }) => others), []);
  const clear = useCallback(() => setAnswers({}), []);
  const value = useMemo(() => ({ form: complete(answers), ready, answer, forget, clear }), [answers, ready, answer, forget, clear]);
  return <context.Provider value={value}>{children}</context.Provider>;
}

export function useAnswers(): AnswersContext {
  const value = useContext(context);
  if (!value) throw new Error('useAnswers needs an AnswersProvider');
  return value;
}
