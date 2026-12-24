import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { ApiError, Block as BlockData, Get, Transaction } from "../api";
import { formatNumber, plural, shorten } from "../format";
import { AddressLink, BlockLink, blockState, Coins, Copy, Facts, PageHead, stateNames, Table, Time, total, TransactionLink, transactionState } from "../parts";

const perPage = 25;
interface Data { block: BlockData; transactions: Transaction[]; page: number }

export async function loadBlock(get: Get, { hash }: Record<string, string>, query: URLSearchParams): Promise<Data> {
  const { header, verboseData, explorer } = await get<BlockData>(`/blocks/${encodeURIComponent(hash)}`);
  const ids = verboseData.transactionIds;
  const page = Math.floor(Number(query.get('page') ?? 1));
  if (!(page >= 1 && (page - 1) * perPage < Math.max(1, ids.length))) throw new ApiError(404, 'This block has no such page of transactions.');
  const wanted = ids.slice((page - 1) * perPage, page * perPage);
  const found = await get<Transaction[]>('/transactions/search?resolve_previous_outpoints=light&signature_scripts=false', { transactionIds: wanted });
  const transactions = wanted.map((id) => found.find(({ transaction_id }) => transaction_id === id) ?? { transaction_id: id });
  // The transactions the block came with are as many as it has. The page needs only its own.
  return { block: { header, verboseData, explorer }, transactions, page };
}

const Hashes = ({ hashes, none }: { hashes: string[]; none: string }) => (
  hashes.length === 0 ? <>{none}</> : <ul className="hashes">{hashes.map((hash) => <li key={hash}><BlockLink hash={hash} /></li>)}</ul>
);

export function Block({ data: { block: { header, verboseData, explorer }, transactions, page } }: { data: Data }) {
  const { hash } = verboseData;
  const isMerged = !!explorer?.mergedBy;
  const state = blockState({ isChainBlock: verboseData.isChainBlock, isMerged, isRed: !!explorer?.isRed });
  const count = verboseData.transactionIds.length;
  const pages = Math.ceil(count / perPage);
  const parents = header.parents[0]?.parentHashes ?? [];
  const mergeSet = [...verboseData.mergeSetBluesHashes, ...verboseData.mergeSetRedsHashes];
  return (
    <main>
      <Helmet><title>{`Block ${shorten(hash)}`}</title></Helmet>
      <PageHead>
        <h1>Block <span className="score">{formatNumber(header.blueScore)}</span></h1>
        <p className="whole-id">{hash} <Copy text={hash} /></p>
      </PageHead>
      <Facts facts={[
        ['State', <span className={`state ${state}`}>{stateNames[state]}</span>],
        ['Added', <Time at={header.timestamp} exact />],
        ...(explorer ? [
          ['Confirmations', formatNumber(explorer.confirmations)],
          ['Merged by', explorer.mergedBy ? <BlockLink hash={explorer.mergedBy} /> : 'No block yet'],
          ['Miner', <AddressLink address={explorer.minerAddress} />],
          ['Miner’s note', explorer.minerData || 'None'],
        ] as [string, React.ReactNode][] : []),
      ]} />
      <Table caption={`${plural(count, 'transaction')}${pages > 1 ? `, page ${page} of ${pages}` : ''}`} empty="This block has no transactions."
        columns={['Transaction', 'From', 'To', '#Amount', '#Fee', 'State']}
        rows={transactions.map((transaction) => ({
          key: transaction.transaction_id,
          cells: [<TransactionLink id={transaction.transaction_id} />, <Ends addresses={(transaction.inputs ?? []).map((input) => input.previous_outpoint_address ?? '')} none="New coins" />,
            <Ends addresses={(transaction.outputs ?? []).map((output) => output.script_public_key_address)} none="Nobody" />,
            <Coins amount={total(transaction.outputs)} />, transaction.fee === undefined || transaction.is_coinbase ? '–' : <Coins amount={transaction.fee} />, transactionState(transaction)],
        }))} />
      <nav className="pages" aria-label="More transactions of this block">
        {page > 1 && <Link to={`/blocks/${hash}?page=${page - 1}`}>Previous page</Link>}
        {page < pages && <Link to={`/blocks/${hash}?page=${page + 1}`}>Next page</Link>}
      </nav>
      <h2>Place in the DAG</h2>
      <Facts facts={[
        [plural(parents.length, 'parent'), <Hashes hashes={parents} none="None: this is the first block" />],
        [plural(verboseData.childrenHashes.length, 'child', 'children'), <Hashes hashes={verboseData.childrenHashes} none="None yet" />],
        [`Merges ${plural(mergeSet.length, 'block')}`, <Hashes hashes={mergeSet} none="None" />],
      ]} />
      <h2>Header</h2>
      <Facts facts={[
        ['Blue score', formatNumber(header.blueScore)], ['DAA score', formatNumber(header.daaScore)],
        ['Difficulty', formatNumber(verboseData.difficulty, 2)], ['Bits', header.bits.toString(16)], ['Nonce', header.nonce],
        ['Blue work', header.blueWork], ['Version', header.version],
        ['Transactions’ Merkle root', <span className="id">{header.hashMerkleRoot}</span>],
        ['Accepted IDs’ Merkle root', <span className="id">{header.acceptedIdMerkleRoot}</span>],
        ['Coins’ commitment', <span className="id">{header.utxoCommitment}</span>],
        ['Pruning point', <BlockLink hash={header.pruningPoint} />],
      ]} />
    </main>
  );
}

/** The addresses of one side of a transaction, each once and only the first by name. */
function Ends({ addresses, none }: { addresses: string[]; none: string }) {
  const different = [...new Set(addresses)];
  if (different.length === 0) return <>{none}</>;
  return <><AddressLink address={different[0]} />{different.length > 1 && ` and ${different.length - 1} more`}</>;
}
