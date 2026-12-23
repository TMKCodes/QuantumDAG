import { FormEvent, ReactNode, useEffect, useRef, useState } from "react";
import { Helmet } from "react-helmet-async";
import { useNavigate, useParams } from "react-router";
import { useAnswers } from "../answers";
import { Dag } from "../Dag";
import { checkFork, Field, finalSupply, firstStepWithProblem, Fork, forkPath, list, localTime, Problem, steps } from "../fork";
import { NotFound } from "./NotFound";

/** An input with its label, hint and problem, all under the field's name. */
type FieldRenderer = (field: Field, label: string, options?: {
  hint?: ReactNode;
  lines?: number;
  input?: React.InputHTMLAttributes<HTMLInputElement>;
}) => ReactNode;

const code = { autoComplete: 'off', autoCapitalize: 'none', spellCheck: false } as const;

function NameStep({ field }: { field: FieldRenderer }) {
  const { form } = useAnswers();
  return (
    <>
      {field('name', 'Network name', { hint: 'For example Moonshot.', input: { maxLength: 40 } })}
      <div className="row">
        {field('ticker', 'Coin ticker', { hint: '2 to 8 letters, shown next to amounts.', input: { ...code, maxLength: 8 } })}
        {field('addressPrefix', 'Address prefix', {
          hint: <>Addresses will look like <b>{form.addressPrefix || 'moonshot'}:qz8h…</b></>, input: { ...code, maxLength: 20 },
        })}
      </div>
      <details>
        <summary>More about the name</summary>
        {field('id', 'Short name for files', {
          hint: <>Your programs will be called <b>{form.id || 'moonshot'}-node</b> and so on.</>, input: { ...code, maxLength: 20 },
        })}
        {field('website', 'Website (optional)', { input: { type: 'url', maxLength: 200, placeholder: 'https://' } })}
        {field('genesisMessage', 'Message in the first block (optional)', {
          hint: 'Stays in the ledger for good. Up to 100 characters.', input: { maxLength: 100 },
        })}
      </details>
    </>
  );
}

function CoinsStep({ field, fork }: { field: FieldRenderer; fork: Fork | null }) {
  return (
    <>
      <p>Miners earn every coin. The network makes 10 blocks per second, and each block pays its miner a reward that gets smaller every year.</p>
      <div className="row">
        {field('blockReward', 'Coins per block in the first year', { input: { inputMode: 'decimal' } })}
        {field('yearlyReductionPermille', 'Lower the reward each year by (%)', { input: { inputMode: 'decimal' } })}
      </div>
      {fork && (
        <table className="supply">
          <caption>Coins that will exist</caption>
          <tbody>
            {fork.launchCoins !== '0' && <tr><th scope="row">From the launch bonus</th><td>{fork.launchCoins}</td></tr>}
            {fork.supply.map(({ years, coins }) => (
              <tr key={years}><th scope="row">After {years} {years === 1 ? 'year' : 'years'}</th><td>{coins}</td></tr>
            ))}
            <tr><th scope="row">In the end</th><td>{fork.endless ? 'No limit' : fork.finalSupply}</td></tr>
          </tbody>
        </table>
      )}
      <details>
        <summary>Launch bonus</summary>
        <p>You can pay a different reward for the first blocks. A large bonus goes to whoever mines first, which is usually the founder, so people will ask about it. Leave both at 0 for none.</p>
        <div className="row">
          {field('launchBlocks', 'Number of launch blocks', { hint: '36,000 blocks take about an hour.', input: { inputMode: 'numeric' } })}
          {field('launchBlockReward', 'Coins per launch block', { input: { inputMode: 'decimal' } })}
        </div>
      </details>
    </>
  );
}

function NetworkStep({ field }: { field: FieldRenderer }) {
  const { form, answer } = useAnswers();
  const choice = (value: 'now' | 'later', label: string) => (
    <label className="choice">
      <input type="radio" name="when" value={value} checked={form.when === value} onChange={() => answer('when', value)} /> {label}
    </label>
  );
  return (
    <>
      <fieldset className="field">
        <legend>Start of the network</legend>
        {choice('now', 'As soon as I run it')}
        {choice('later', 'At a set time, so everyone can start mining together')}
        <div className="later" hidden={form.when !== 'later'}>
          {field('genesisTimestamp', 'Start time, in your time zone', { input: { type: 'datetime-local' } })}
        </div>
      </fieldset>
      {field('seedNodes', 'Address of your first node (optional)', {
        lines: 2, hint: 'The public IP address or host name of a computer that will always be on. Other nodes find the network through it. Put each address on its own line.',
      })}
      <details>
        <summary>Ports and DNS seeders</summary>
        <div className="row">
          {field('p2pPort', 'Port for other nodes', { hint: 'Open this one to the internet.', input: { inputMode: 'numeric' } })}
          {field('rpcPort', 'Port for wallets and miners', { hint: 'Keep this one private.', input: { inputMode: 'numeric' } })}
        </div>
        {field('dnsSeeds', 'DNS seeders', { lines: 2, hint: 'Only if you will run one. The package includes the program.' })}
      </details>
    </>
  );
}

function CheckStep({ fork }: { fork: Fork | null }) {
  const { form } = useAnswers();
  const bonus = fork && fork.launchCoins !== '0' ? `${fork.launchCoins} ${fork.ticker}, in the first ${form.launchBlocks} blocks` : 'None';
  return (
    <>
      <p>The name, prefix, rewards and start cannot change once people use the network.</p>
      {fork && (
        <dl className="summary">
          <dt>Name</dt><dd>{fork.name}</dd>
          <dt>Ticker</dt><dd>{fork.ticker}</dd>
          <dt>Addresses</dt><dd>{form.addressPrefix}:qz8h…</dd>
          <dt>Block reward</dt><dd>{form.blockReward} {fork.ticker}, {form.yearlyReductionPermille}% less each year</dd>
          <dt>Launch bonus</dt><dd>{bonus}</dd>
          <dt>Coins in the end</dt><dd>{finalSupply(fork)}</dd>
          <dt>Starts</dt><dd>{form.when === 'later' ? localTime(fork.startTime) : 'As soon as you run it'}</dd>
          <dt>First node</dt><dd>{list(form.seedNodes).join('\n') || 'None. Others have to enter an address to join.'}</dd>
          <dt>Ports</dt><dd>{form.p2pPort} for other nodes, {form.rpcPort} for wallets and miners</dd>
        </dl>
      )}
    </>
  );
}

const titles = {
  name: 'What is it called?', coins: 'How are coins created?', network: 'When and where does it run?', check: 'Is this right?',
};

export const Create = () => {
  const { step } = useParams();
  const index = steps.findIndex(({ name }) => name === step);
  // The key gives every step a fresh state.
  return index === -1 ? <NotFound /> : <Step key={index} index={index} />;
};

function Step({ index }: { index: number }) {
  const { name: step } = steps[index];
  const { form, ready, answer, forget } = useAnswers();
  const navigate = useNavigate();
  const formElement = useRef<HTMLFormElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const [problems, setProblems] = useState<Problem[]>([]);
  const [fork, setFork] = useState<Fork | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
    window.scrollTo(0, 0);
  }, []);

  // The coins and the summary follow the answers. The other steps check when they are left.
  const live = step === 'coins' || step === 'check';
  useEffect(() => {
    if (!live || !ready) return;
    let current = true;
    const timer = setTimeout(async () => {
      try {
        const answer = await checkFork(form);
        if (!current) return;
        const earlier = firstStepWithProblem(answer.problems, index - 1);
        if (earlier !== -1) {
          navigate(`/create/${steps[earlier].name}`, { replace: true });
          return;
        }
        setProblems(answer.problems);
        setFork(answer.problems.length === 0 ? answer : null);
        setError('');
      } catch (problem) {
        if (current) setError((problem as Error).message);
      }
    }, fork ? 200 : 0);
    return () => {
      current = false;
      clearTimeout(timer);
    };
    // Only the answers matter: a new result must not ask for the next one.
  }, [form, ready, live]);

  const showFirstProblem = () => requestAnimationFrame(() => {
    const invalid = formElement.current?.querySelector<HTMLElement>('[aria-invalid=true]');
    const details = invalid?.closest('details');
    if (details) details.open = true;
    invalid?.focus();
  });

  const next = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const answer = await checkFork(form);
      const wrong = firstStepWithProblem(answer.problems, index);
      if (wrong === index) {
        setProblems(answer.problems);
        showFirstProblem();
      } else if (wrong !== -1) {
        navigate(`/create/${steps[wrong].name}`);
      } else if (index < steps.length - 1) {
        navigate(`/create/${steps[index + 1].name}`);
      } else if (answer.problems.length > 0) {
        setError(answer.problems[0].message);
      } else {
        navigate(forkPath(answer.definition));
      }
    } catch (problem) {
      setError((problem as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const field: FieldRenderer = (name, label, { hint, lines, input } = {}) => {
    const problem = problems.find((candidate) => candidate.field === name)?.message;
    const shared = {
      id: name,
      value: form[name],
      'aria-invalid': problem ? true : undefined,
      'aria-describedby': `${hint ? `${name}-hint ` : ''}${name}-error`,
      onChange: (event: { target: { value: string } }) => {
        answer(name, name === 'ticker' ? event.target.value.toUpperCase() : event.target.value);
        if (!live) setProblems((current) => current.filter((candidate) => candidate.field !== name));
      },
      // An emptied field gets its suggestion back, but not while the visitor is still typing.
      onBlur: () => { if (form[name] === '') forget(name); },
    };
    return (
      <div className="field">
        <label htmlFor={name}>{label}</label>
        {lines ? <textarea {...shared} {...code} rows={lines} /> : <input autoComplete="off" {...input} {...shared} />}
        {hint && <p className="hint" id={`${name}-hint`}>{hint}</p>}
        <p className="error" id={`${name}-error`}>{problem}</p>
      </div>
    );
  };

  const last = index === steps.length - 1;
  return (
    <>
      <Helmet><title>{`${titles[step]} Create a QuantumDAG fork`}</title></Helmet>
      <Dag name={form.name} done={1 + index * 2} />
      <main>
        <form ref={formElement} className="sheet" noValidate onSubmit={next}>
          <ol className="steps">
            {steps.map(({ name, label }, position) => <li key={name} aria-current={position === index ? 'step' : undefined}>{label}</li>)}
          </ol>
          <h1 tabIndex={-1} ref={heading}>{titles[step]}</h1>
          <noscript><p className="error">This form needs JavaScript. Turn it on and reload the page.</p></noscript>
          {step === 'name' && <NameStep field={field} />}
          {step === 'coins' && <CoinsStep field={field} fork={fork} />}
          {step === 'network' && <NetworkStep field={field} />}
          {step === 'check' && <CheckStep fork={fork} />}
          <p className="error" role="alert">{error}</p>
          <div className="actions">
            <button className="primary" disabled={busy || !ready}>{last ? 'Create the fork' : 'Continue'}</button>
            <button type="button" className="link" onClick={() => navigate(index === 0 ? '/' : `/create/${steps[index - 1].name}`)}>Back</button>
          </div>
        </form>
      </main>
    </>
  );
}
