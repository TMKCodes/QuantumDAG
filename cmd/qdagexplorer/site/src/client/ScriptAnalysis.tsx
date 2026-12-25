import { useEffect, useMemo, useRef, useState } from "react";
import { formatNumber, plural } from "./format";
import { AddressLink } from "./parts";
import { Analysis, numberOf, Script, stacksOf } from "./scripts";

const names: Record<Script['role'], [name: string, what: string]> = {
  signature: ['Signature script', 'What the spender shows. It can only put data on the stack.'],
  output: ['Output script', 'The condition the coins were sent with.'],
  redeem: ['Redeem script', 'The condition behind the hash in the output script. The spender shows it.'],
};
const results = { valid: 'The scripts allow this', invalid: 'The scripts do not allow this', unknown: 'No result', output: 'This is an output script' };

/** Bytes in hex. Long ones are cut, and open on a click. */
function Bytes({ hex }: { hex: string }) {
  if (hex.length <= 64) return <span className="id">{hex}</span>;
  return <details><summary><span className="id">{hex.slice(0, 16)}…{hex.slice(-16)}</span></summary><span className="id">{hex}</span></details>;
}

/** The engine's messages start with a small letter. */
const sentence = (text = '') => text.charAt(0).toUpperCase() + text.slice(1);

const sizeOf = (hex: string) => plural(hex.length / 2, 'byte');

function Item({ hex }: { hex: string }) {
  const number = numberOf(hex);
  if (hex === '') return <>Empty, counts as 0 and false</>;
  return <><Bytes hex={hex} /> <small>{sizeOf(hex)}{number !== undefined && `, as a number ${formatNumber(number)}`}</small></>;
}

function Stack({ title, items, kept }: { title: string; items: string[]; kept: number }) {
  return (
    <>
      <h3>{title}</h3>
      {items.length === 0 ? <p className="empty">Nothing is on it.</p> : (
        <ol className="stack">
          {items.map((hex, index) => ({ hex, index })).reverse().map(({ hex, index }) => (
            <li key={index} className={index >= kept ? 'fresh' : undefined}><Item hex={hex} />{index >= kept && <small className="mark">new</small>}</li>
          ))}
        </ol>
      )}
    </>
  );
}

const firstShown = 200;
function Listing({ script, reached, current, skipped, onPick }: {
  script: Script; reached: Map<number, number>; current?: number; skipped: Set<number>; onPick: (position: number) => void;
}) {
  const [isWhole, setWhole] = useState(false);
  const shown = isWhole || (current ?? 0) >= firstShown ? script.instructions : script.instructions.slice(0, firstShown);
  const [name, what] = names[script.role];
  const list = useRef<HTMLOListElement>(null);
  // Only the list moves, so that the buttons stay under the pointer
  useEffect(() => {
    const item = list.current?.querySelector<HTMLElement>('[aria-current]');
    if (!item) return;
    const { top, bottom } = list.current!.getBoundingClientRect();
    const place = item.getBoundingClientRect();
    if (place.top < top) list.current!.scrollTop -= top - place.top;
    if (place.bottom > bottom) list.current!.scrollTop += place.bottom - bottom;
  }, [current]);
  return (
    <section className="script">
      <h2>{name}</h2>
      <p>{what} {sizeOf(script.hex)}.{script.address && <> It pays <AddressLink address={script.address} />.</>}</p>
      {script.instructions.length === 0 && !script.problem && <p className="empty">It is empty.</p>}
      <ol className="instructions" ref={list}>
        {shown.map((instruction, index) => {
          const position = reached.get(index);
          return (
            <li key={index} aria-current={index === current ? 'step' : undefined} className={skipped.has(index) ? 'skipped' : undefined}>
              <span className="offset">{instruction.offset}</span>
              <div>
                {position === undefined ? <code>{instruction.opcode}</code>
                  : <button type="button" className="opcode" title="Show the stack after this" onClick={() => onPick(position)}>{instruction.opcode}</button>}
                {' '}{instruction.data && <Bytes hex={instruction.data} />}
                <small>{instruction.meaning}.{skipped.has(index) && ' Skipped, because its branch is not taken.'}</small>
              </div>
            </li>
          );
        })}
      </ol>
      {shown.length < script.instructions.length && <button type="button" onClick={() => setWhole(true)}>Show all {formatNumber(script.instructions.length)} instructions</button>}
      {script.problem && <p className="problem">It cannot be read past here: {script.problem}.</p>}
      {script.hex && <details><summary>As hex</summary><p className="id payload">{script.hex}</p></details>}
    </section>
  );
}

/** Scripts, and what the engine did with them, one instruction after the other. */
export function ScriptAnalysis({ analysis: { scripts, steps, isShortened, result } }: { analysis: Analysis }) {
  // A run that failed opens where it did
  const [position, setPosition] = useState(result.status === 'invalid' && !isShortened ? steps.length : 0);
  const stacks = useMemo(() => stacksOf(steps), [steps]);
  const step = position > 0 ? steps[position - 1] : undefined;
  const next = steps[position];
  const { stack, alt } = stacks[position];
  const hasAlt = steps.some(({ altPushed }) => altPushed.length > 0);
  const isLast = position === steps.length;
  const opcode = step && scripts[step.script].instructions[step.instruction];
  return (
    <>
      <p className={`result ${result.status}`}><strong>{results[result.status]}.</strong>{' '}
        {result.status === 'valid' ? 'They ran to the end and left one item, which is true.' : <>{sentence(result.message)}{result.code && <>: <code>{result.code}</code>.</>}</>}
      </p>
      {result.status === 'output' && <p>To see a payment that spends coins like these, open its transaction and choose “Script” at one of its inputs. That runs both scripts.</p>}
      <p className="hint">Below, x is the item on top of the stack, and a and b are the two on top, b the upper one. The numbers on the left count bytes.</p>
      <div className="debugger">
        <div>
          {scripts.map((script, index) => result.status === 'output' && script.role === 'signature' ? null : (
            <Listing key={script.role} script={script} current={step?.script === index ? step.instruction : undefined} onPick={setPosition}
              reached={new Map(steps.flatMap((ran, at) => (ran.script === index ? [[ran.instruction, at + 1]] : [])))}
              skipped={new Set(steps.filter((ran) => ran.script === index && ran.isSkipped).map((ran) => ran.instruction))} />
          ))}
        </div>
        {steps.length > 0 && (
          <section className="machine" aria-label="The run">
            <h2>The run</h2>
            <p className="controls">
              <button type="button" className="quiet" disabled={position === 0} onClick={() => setPosition(0)}>Start</button>
              <button type="button" disabled={position === 0} onClick={() => setPosition(position - 1)}>Back</button>
              <button type="button" disabled={isLast} onClick={() => setPosition(position + 1)}>Next</button>
              <button type="button" className="quiet" disabled={isLast} onClick={() => setPosition(steps.length)}>End</button>
            </p>
            <div aria-live="polite">
              <p>{opcode ? <>Step {position} of {steps.length}: <code>{opcode.opcode}</code> in the {names[scripts[step.script].role][0].toLowerCase()}.</>
                : `Nothing has run yet. There are ${plural(steps.length, 'step')}.`}</p>
              {step?.script === 1 && next?.script === 2 && <p>The hash is right, so the script behind it runs next, with what is left on the stack.</p>}
              {isLast && isShortened && <p className="notice">The run went on, but it is too long to show the rest.</p>}
              {isLast && !isShortened && result.status === 'invalid' && <p className="problem">The run ends here.</p>}
              {isLast && result.status === 'unknown' && <p className="notice">The run stops here.</p>}
            </div>
            <Stack title="Stack, the top first" items={stack} kept={step ? step.kept : 0} />
            {hasAlt && <Stack title="Second stack" items={alt} kept={step ? step.altKept : 0} />}
          </section>
        )}
      </div>
    </>
  );
}
