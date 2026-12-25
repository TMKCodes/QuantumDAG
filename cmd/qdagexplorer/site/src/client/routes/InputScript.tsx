import { ReactNode } from "react";
import { Helmet } from "react-helmet-async";
import { Get } from "../api";
import { shorten } from "../format";
import { AddressLink, Coins, Facts, PageHead, TransactionLink } from "../parts";
import { ScriptAnalysis } from "../ScriptAnalysis";
import { Analysis } from "../scripts";

export const loadInputScript = (get: Get, { id, index }: Record<string, string>) => (
  get<Analysis>(`/transactions/${encodeURIComponent(id)}/inputs/${encodeURIComponent(index)}/script`)
);

export function InputScript({ data: analysis }: { data: Analysis }) {
  const { transactionId, index, coin, sequence, lockTime, sigOpCount, countedSigOps, isAccepted } = analysis.input!;
  return (
    <main>
      <Helmet><title>{`Script of input ${index}, transaction ${shorten(transactionId)}`}</title></Helmet>
      <PageHead>
        <h1>Script of input {index}</h1>
        <p>Of the transaction <TransactionLink id={transactionId} />. The network runs these scripts to decide whether the input can spend its coins.</p>
      </PageHead>
      <Facts facts={[
        ...(coin ? [
          ['Spends', <Coins amount={coin.amount} />], ['Of', <AddressLink address={coin.script_public_key_address} />],
          ['From transaction', <><TransactionLink id={coin.transaction_id} />, output {coin.index}</>],
        ] as [string, ReactNode][] : []),
        ['Signature checks', countedSigOps === undefined || countedSigOps === sigOpCount ? sigOpCount : `${sigOpCount} declared, ${countedSigOps} counted`],
        ['Sequence', BigInt(sequence).toLocaleString('en-US')],
        ['Lock time', lockTime === '0' ? 'None' : BigInt(lockTime).toLocaleString('en-US')],
      ]} />
      {isAccepted && analysis.result.status === 'unknown' && <p className="notice">The network ran these scripts itself before it accepted the transaction.</p>}
      <ScriptAnalysis analysis={analysis} />
    </main>
  );
}
