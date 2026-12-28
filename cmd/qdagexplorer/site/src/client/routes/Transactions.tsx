import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { Get, TransactionSummary } from "../api";
import { Coins, Following, PageHead, Table, Time, TransactionLink } from "../parts";
import { browserGet, useNewest } from "../site";

interface Data { transactions: TransactionSummary[]; next: string }

const isWithoutRewards = (query: URLSearchParams) => query.get('rewards') === 'no';

export const loadTransactions = (get: Get, _: Record<string, string>, query: URLSearchParams) => (
  get<Data>(`/transactions/latest?limit=50&coinbases=${!isWithoutRewards(query)}&after=${encodeURIComponent(query.get('after') ?? '')}`)
);

export const TransactionTable = ({ caption, transactions, short }: { caption: string; transactions: TransactionSummary[]; short?: boolean }) => (
  <Table caption={caption} empty="There are no transactions here yet."
    columns={['Transaction', 'Accepted', '#Amount', ...(short ? [] : ['#Fee', 'Signature', '#Inputs', '#Outputs'])]}
    rows={transactions.map((transaction) => ({
      key: transaction.transaction_id,
      cells: [<><TransactionLink id={transaction.transaction_id} />{transaction.is_coinbase && <> <span className="tag">mining reward</span></>}</>, <Time at={transaction.time} />,
        <Coins amount={transaction.amount} decimals={short ? 4 : 8} />,
        ...(short ? [] : [transaction.is_coinbase ? '–' : <Coins amount={transaction.fee} />, transaction.signature_types?.join(', ') || '–', transaction.inputs, transaction.outputs])],
    }))} />
);

export function Transactions({ data: first, query }: { data: Data; query: URLSearchParams }) {
  const isNewest = !query.get('after');
  const newest = useNewest(first, () => loadTransactions(browserGet, {}, query), isNewest);
  const { data } = newest;
  const without = isWithoutRewards(query);
  const path = without ? '/transactions?rewards=no' : '/transactions';
  return (
    <main>
      <Helmet><title>Transactions</title></Helmet>
      <PageHead>
        <h1>Transactions</h1>
        <p>Transactions that the network accepted. The amount is all that was sent, with the change that went back to the sender.</p>
        <nav className="ranges" aria-label="Transactions shown">
          <Link to="/transactions" aria-current={without ? undefined : 'true'}>All</Link>
          <Link to="/transactions?rewards=no" aria-current={without ? 'true' : undefined}>Without mining rewards</Link>
        </nav>
      </PageHead>
      {isNewest && <Following newest={newest} />}
      <TransactionTable caption={query.get('after') ? 'Older transactions' : 'Newest first'} transactions={data.transactions} />
      <nav className="pages" aria-label="More transactions">
        {query.get('after') && <Link to={path}>Newest</Link>}
        {data.next && <Link to={`${path}${without ? '&' : '?'}after=${data.next}`}>Older</Link>}
      </nav>
    </main>
  );
}
