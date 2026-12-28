import { ReactNode, useState } from "react";
import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { Get, Input, Transaction as TransactionData } from "../api";
import { formatNumber, plural, shorten } from "../format";
import { AddressLink, BlockLink, Coins, Copy, Facts, PageHead, Time, total, TransactionLink, transactionState } from "../parts";

export const loadTransaction = (get: Get, { id }: Record<string, string>) => (
  get<TransactionData>(`/transactions/${encodeURIComponent(id)}?resolve_previous_outpoints=light`)
);

const signatureOf = ({ signature_type: type, multisig }: Input) => type && (multisig ? `${type} multisig, ${multisig}` : type);

const firstShown = 50;
function Side({ title, items }: { title: string; items: ReactNode[] }) {
  const [isWhole, setWhole] = useState(false);
  return (
    <section>
      <h2>{title}</h2>
      <ul className="ends">{(isWhole ? items : items.slice(0, firstShown)).map((item, index) => <li key={index}>{item}</li>)}</ul>
      {items.length > firstShown && !isWhole && <button type="button" onClick={() => setWhole(true)}>Show all {items.length}</button>}
    </section>
  );
}

export function Transaction({ data: transaction }: { data: TransactionData }) {
  const id = transaction.transaction_id;
  const { inputs = [], outputs = [], block_hash: blocks = [] } = transaction;
  const state = transactionState(transaction);
  const signatures = [...new Set(inputs.map(signatureOf))];
  const knownSignatures = signatures.filter((signature) => signature !== undefined);
  return (
    <main>
      <Helmet><title>{`Transaction ${shorten(id)}`}</title></Helmet>
      <PageHead>
        <h1>{transaction.is_coinbase ? 'Mining reward' : 'Transaction'}</h1>
        <p className="whole-id">{id} <Copy text={id} /></p>
      </PageHead>
      <Facts facts={[
        ['State', transaction.is_accepted && transaction.confirmations !== undefined ? `${state}, ${plural(transaction.confirmations, 'confirmation')}` : state],
        ['Amount', <Coins amount={total(outputs)} />],
        ...(transaction.fee === undefined || transaction.is_coinbase ? [] : [['Fee', <Coins amount={transaction.fee} />] as [string, ReactNode]]),
        ...(knownSignatures.length > 0 ? [[knownSignatures.length > 1 ? 'Signatures' : 'Signature', knownSignatures.join('; ')] as [string, ReactNode]] : []),
        ...(transaction.accepting_block_time ? [['Accepted', <Time at={transaction.accepting_block_time} exact />] as [string, ReactNode]]
          : transaction.block_time ? [['Mined', <Time at={transaction.block_time} exact />] as [string, ReactNode]] : []),
        ...(transaction.accepting_block_hash ? [['Accepted by block', <BlockLink hash={transaction.accepting_block_hash} />] as [string, ReactNode]] : []),
        ...(blocks.length > 0 ? [[blocks.length > 1 ? 'In blocks' : 'In block', <ul className="hashes">{blocks.map((hash) => <li key={hash}><BlockLink hash={hash} /></li>)}</ul>] as [string, ReactNode]] : []),
        ...(transaction.mass && transaction.mass !== '0' ? [['Mass', formatNumber(Number(transaction.mass))] as [string, ReactNode]] : []),
      ]} />
      {!transaction.is_accepted && !transaction.is_in_mempool && blocks.length > 0 && (
        <p className="notice">The network has not accepted this transaction. Either its block was mined a moment ago, or another transaction spent the same coins first.</p>
      )}
      <div className="columns sides">
        <Side title={inputs.length === 0 ? 'New coins' : `From ${plural(inputs.length, 'input')}`} items={inputs.length === 0
          ? ['This transaction creates coins, so it has no inputs.']
          : inputs.map((input) => (
            <>
              {input.previous_outpoint_address === undefined ? 'Unknown address' : <AddressLink address={input.previous_outpoint_address} />}
              {input.previous_outpoint_amount !== undefined && <Coins amount={input.previous_outpoint_amount} />}
              <small>from <TransactionLink id={input.previous_outpoint_hash} />, output {input.previous_outpoint_index}. {signatures.length > 1 && signatureOf(input) && <>Signed with {signatureOf(input)}. </>}<Link to={`/transactions/${id}/inputs/${input.index}`}>Script</Link></small>
            </>
          ))} />
        <Side title={`To ${plural(outputs.length, 'output')}`} items={outputs.map((output) => (
          <>
            {output.script_public_key_address ? <AddressLink address={output.script_public_key_address} /> : <span className="id">Script {output.script_public_key}</span>}
            <Coins amount={output.amount} />
            <small>{output.spent_by ? <>spent in <TransactionLink id={output.spent_by} /></> : transaction.is_accepted ? 'not spent' : 'not spendable yet'}{output.script_public_key.length <= 4000 && <>. <Link to={`/scripts?output=${output.script_public_key}`}>Script</Link></>}</small>
          </>
        ))} />
      </div>
      {transaction.payload && <><h2>Payload</h2><p className="id payload">{transaction.payload}</p></>}
    </main>
  );
}
