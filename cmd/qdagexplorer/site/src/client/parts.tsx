import { ReactNode, useState } from "react";
import { Link } from "react-router";
import { Amount, BlockSummary, Transaction } from "./api";
import { formatAge, formatCoins, formatTime, shorten } from "./format";
import { Newest, useSite } from "./site";

export const BlockLink = ({ hash, full }: { hash: string; full?: boolean }) => (
  <Link className="id" to={`/blocks/${hash}`} title={full ? undefined : hash}>{full ? hash : shorten(hash)}</Link>
);
export const TransactionLink = ({ id, full }: { id: string; full?: boolean }) => (
  <Link className="id" to={`/transactions/${id}`} title={full ? undefined : id}>{full ? id : shorten(id)}</Link>
);
export const AddressLink = ({ address, tag, full }: { address: string; tag?: string; full?: boolean }) => (
  address === '' ? <>No address</> : <Link className="id" to={`/addresses/${address}`} title={address}>{tag || (full ? address : shorten(address))}</Link>
);

/** What a page is about, on the band that goes on from the header. */
export const PageHead = ({ children }: { children: ReactNode }) => <div className="head">{children}</div>;

export function Time({ at, exact }: { at: number; exact?: boolean }) {
  const { now } = useSite();
  if (!at) return <>Unknown</>;
  const age = formatAge(now - at);
  const time = formatTime(at);
  return <time dateTime={new Date(at).toISOString()} title={exact ? undefined : time}>{exact ? <>{time}, <span className="age">{age}</span></> : age}</time>;
}

export function Coins({ amount, decimals, signed }: { amount: Amount; decimals?: number; signed?: boolean }) {
  const { overview } = useSite();
  const isGain = signed && BigInt(amount) > 0n;
  const sign = isGain ? '+' : '';
  return <span className={isGain ? 'coins gain' : 'coins'}>{sign}{formatCoins(amount, decimals)} {overview.network.ticker}</span>;
}

export function Copy({ text }: { text: string }) {
  const [state, setState] = useState('');
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setState('Copied');
    } catch {
      setState('Not allowed');
    }
    setTimeout(() => setState(''), 2000);
  };
  return <button type="button" className="copy" onClick={copy}><span aria-live="polite">{state || 'Copy'}</span></button>;
}

export const Facts = ({ facts }: { facts: [name: string, value: ReactNode][] }) => (
  <dl className="facts">{facts.map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
);

/** Rows with a heading for every cell, which narrow screens show next to it. Columns that start with # are numbers. */
export function Table({ caption, columns, rows, empty }: { caption: string; columns: string[]; rows: { key: string; cells: ReactNode[] }[]; empty: string }) {
  if (rows.length === 0) return <p className="empty">{empty}</p>;
  const names = columns.map((column) => column.replace('#', ''));
  const kinds = columns.map((column) => (column.startsWith('#') ? 'number' : undefined));
  return (
    <table>
      <caption>{caption}</caption>
      <thead><tr>{names.map((name, index) => <th key={name} scope="col" className={kinds[index]}>{name}</th>)}</tr></thead>
      <tbody>
        {rows.map(({ key, cells }) => (
          <tr key={key}>{cells.map((cell, index) => <td key={names[index]} data-name={names[index]} className={kinds[index]}>{cell}</td>)}</tr>
        ))}
      </tbody>
    </table>
  );
}

export const blockState = (block: { isChainBlock: boolean; isMerged: boolean; isRed: boolean }) => (
  block.isChainBlock ? 'chain' : block.isRed ? 'red' : block.isMerged ? 'merged' : 'new'
);
export const stateNames = { chain: 'In the selected chain', merged: 'Merged', red: 'Merged as red', new: 'New' };
export const State = ({ state }: { state: keyof typeof stateNames }) => <span className={`state ${state}`}>{stateNames[state]}</span>;

export const BlockTable = ({ caption, blocks, short }: { caption: string; blocks: BlockSummary[]; short?: boolean }) => (
  <Table caption={caption} empty="There are no blocks here."
    columns={['Block', 'State', 'Added', '#Transactions', ...(short ? [] : ['#Blue score', 'Miner'])]}
    rows={blocks.map((block) => ({
      key: block.hash,
      cells: [<BlockLink hash={block.hash} />, <State state={blockState(block)} />, <Time at={block.timestamp} />, block.txCount.toLocaleString('en-US'),
        ...(short ? [] : [block.blueScore.toLocaleString('en-US'), <AddressLink address={block.minerAddress} />])],
    }))} />
);

export function transactionState(transaction: Transaction): string {
  if (transaction.is_in_mempool) return 'Waiting to be mined';
  if (transaction.is_accepted) return 'Accepted';
  return 'Not accepted';
}

export const total = (outputs: { amount: Amount }[] = []) => outputs.reduce((sum, { amount }) => sum + BigInt(amount), 0n).toString();

/** Says whether a list follows the network, and stops it so that a row can be read or clicked. */
export function Following({ newest: { isPaused, isLost, setPaused } }: { newest: Newest<unknown> }) {
  return (
    <p className="following">
      <button type="button" className="quiet" onClick={() => setPaused(!isPaused)}>{isPaused ? 'Continue' : 'Pause'}</button>
      <span role="status" className={isLost && !isPaused ? 'problem' : undefined}>
        {isPaused ? 'The list is paused.' : isLost ? 'The connection to the explorer is lost. It is trying again.' : 'New ones appear by themselves.'}
      </span>
    </p>
  );
}
