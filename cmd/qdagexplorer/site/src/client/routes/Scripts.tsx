import { FormEvent, useState } from "react";
import { Helmet } from "react-helmet-async";
import { Link, useLocation, useNavigate } from "react-router";
import { ApiError, Get } from "../api";
import { PageHead } from "../parts";
import { ScriptAnalysis } from "../ScriptAnalysis";
import { Analysis, analyze, cleanHex } from "../scripts";
import { browserGet } from "../site";

/** Longer addresses are cut off or refused by servers, and an ML-DSA-44 signature with its key has 7,500 digits. */
const longestQuery = 4000;

interface Data { analysis?: Analysis; problem?: string }

async function run(get: Get, output: string, signature: string): Promise<Data> {
  if (!output.trim() && !signature.trim()) return {};
  try {
    return { analysis: await analyze(get, output, signature) };
  } catch (error) {
    // A mistake in the script belongs next to it, not on a page of its own
    if (error instanceof ApiError && error.status === 400) return { problem: error.message };
    throw error;
  }
}

export const loadScripts = (get: Get, _: Record<string, string>, query: URLSearchParams) => run(get, query.get('output') ?? '', query.get('signature') ?? '');

const examples: [name: string, output: string, signature: string][] = [
  ['Add two numbers', '935587', '5253'],
  ['Know a secret', 'a8202cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b982487', '0568656c6c6f'],
  ['Two ways to spend', '6352935587675294558768', '5351'],
];

export function Scripts({ data, query }: { data: Data; query: URLSearchParams }) {
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  const [shown, setShown] = useState({ ...data, count: 0 });
  const [isBusy, setBusy] = useState(false);
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const [output, signature] = ['output', 'signature'].map((name) => cleanHex(String(form.get(name))));
    const isShort = output.length + signature.length <= longestQuery;
    const url = isShort ? `/scripts?${new URLSearchParams({ output, signature })}` : '/scripts';
    if (isShort && url !== pathname + search) {
      navigate(url);
      return;
    }
    // Shown here, so that the address does not name the scripts of before
    window.history.replaceState(window.history.state, '', url);
    setBusy(true);
    const result = await run(browserGet, output, signature).catch((error: Error) => ({ problem: error.message }));
    setShown(({ count }) => ({ ...result, count: count + 1 }));
    setBusy(false);
  };
  return (
    <main>
      <Helmet><title>Script analyzer</title></Helmet>
      <PageHead>
        <h1>Script analyzer</h1>
        <p>Coins are locked with a small program. Paste one to see what it says, and run it step by step in the engine that the network’s nodes use. To see a real payment, open a transaction and choose “Script” at one of its inputs.</p>
      </PageHead>
      {/* A plain form, for browsers without JavaScript. */}
      <form className="scripts" action="/scripts" onSubmit={submit}>
        <p><label htmlFor="output">Output script, in hex</label>
          <textarea id="output" name="output" rows={3} spellCheck={false} autoComplete="off" defaultValue={query.get('output') ?? ''} aria-describedby={shown.problem ? 'script-problem' : undefined} /></p>
        <p><label htmlFor="signature">Signature script, in hex, to run it with</label>
          <textarea id="signature" name="signature" rows={3} spellCheck={false} autoComplete="off" defaultValue={query.get('signature') ?? ''} aria-describedby={shown.problem ? 'script-problem' : undefined} /></p>
        {shown.problem && <p id="script-problem" className="problem" role="alert">{shown.problem}</p>}
        <p><button disabled={isBusy}>Analyze</button></p>
      </form>
      {shown.analysis ? <ScriptAnalysis key={shown.count} analysis={shown.analysis} /> : (
        <nav className="pages examples" aria-label="Examples">
          <span>Or try an example:</span>
          {examples.map(([name, output, signature]) => <Link key={name} to={`/scripts?${new URLSearchParams({ output, signature })}`}>{name}</Link>)}
        </nav>
      )}
    </main>
  );
}
