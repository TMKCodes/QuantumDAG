import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { Address as AddressData, Amount, Get, HistoryEntry, Pending } from "../api";
import { kindOf } from "../addressKinds";
import { Chart, ChartPoint } from "../Chart";
import { formatCompact, formatNumber, shorten, toCoins } from "../format";
import { Coins, Copy, Facts, PageHead, Table, Time, TransactionLink } from "../parts";
import { useSite } from "../site";

interface DayBalance { date: string; balance: Amount }
interface Data { address: AddressData; history: { transactions: HistoryEntry[]; next: string }; pending: Pending[]; days: DayBalance[] }

export async function loadAddress(get: Get, params: Record<string, string>, query: URLSearchParams): Promise<Data> {
  const path = `/addresses/${encodeURIComponent(params.address)}`;
  const [address, history, days, pending] = await Promise.all([
    get<AddressData>(path),
    get<Data['history']>(`${path}/history?limit=25&after=${encodeURIComponent(query.get('after') ?? '')}`),
    get<DayBalance[]>(`${path}/balance-history`),
    // It asks the node, without which the rest is still worth showing
    get<Pending[]>(`${path}/pending`).catch(() => []),
  ]);
  return { address, history, pending, days };
}

const day = 86_400_000;
const shownPending = 10;
/** The balance of every day up to today, of the days on which it changed. */
export function everyDay(days: DayBalance[], now: number): ChartPoint[] {
  const known = days.filter(({ date }) => date !== '').map(({ date, balance }) => ({ time: Date.parse(date), value: toCoins(balance) })).sort((a, b) => a.time - b.time);
  const points: ChartPoint[] = [];
  known.forEach((point, index) => {
    const end = known[index + 1]?.time ?? Math.floor(now / day) * day + 1;
    for (let { time } = point; time < end; time += day) points.push({ time, value: point.value });
  });
  return points;
}

export function Address({ data: { address, history, pending, days }, query }: { data: Data; query: URLSearchParams }) {
  const { now, overview: { index } } = useSite();
  const points = everyDay(days, now);
  const kind = kindOf(address.address);
  return (
    <main>
      <Helmet><title>{address.tag || `Address ${shorten(address.address)}`}</title></Helmet>
      <PageHead>
        <h1>{address.tag || 'Address'}</h1>
        <p className="whole-id">{address.address} <Copy text={address.address} /></p>
      </PageHead>
      <Facts facts={[
        ['Balance', <Coins amount={address.balance} />], ['Unspent outputs', formatNumber(address.coins)],
        ['Received', <Coins amount={address.received} />], ['Sent', <Coins amount={address.sent} />],
        ['Transactions', formatNumber(address.transactions)],
        ...(kind ? [['Signature', <Link to="/wiki/addresses">{kind.signature}</Link>] as [string, React.ReactNode]] : []),
        ['First seen', address.firstSeen ? <Time at={address.firstSeen} exact /> : 'Never'],
        ['Last seen', address.lastSeen ? <Time at={address.lastSeen} exact /> : 'Never'],
      ]} />
      {index.historyStart > 0 && <p className="hint">The balance is complete. Received, sent and the list below have only what this explorer has seen.</p>}
      {points.length > 1 && <Chart title="Balance" kind="line" step={day} points={points} format={(value, digits) => (digits ? formatCompact(value, digits) : formatNumber(value, 2))} note="At the end of each day, UTC." />}
      {pending.length > 0 && (
        <Table caption={pending.length > shownPending ? `${formatNumber(pending.length)} waiting to be mined, of which ${shownPending} are shown` : 'Waiting to be mined'} columns={['Transaction', '#Pays this address', '#Fee']} empty=""
          rows={pending.slice(0, shownPending).map((entry) => ({
            key: entry.transaction_id,
            cells: [<>{<TransactionLink id={entry.transaction_id} />}{entry.is_sending && ' sent from here'}</>, <Coins amount={entry.received} />, <Coins amount={entry.fee} />],
          }))} />
      )}
      <Table caption={query.get('after') ? 'Older transactions' : 'Transactions'} empty="This address has no transactions here."
        columns={['Transaction', 'Accepted', '#Change', '#Confirmations']}
        rows={history.transactions.map((entry) => ({
          key: entry.transaction_id,
          cells: [<><TransactionLink id={entry.transaction_id} />{entry.is_coinbase && <> <span className="tag">mining reward</span></>}</>, <Time at={entry.time} />,
            <Coins amount={(BigInt(entry.received) - BigInt(entry.sent)).toString()} signed />, formatNumber(entry.confirmations)],
        }))} />
      <nav className="pages" aria-label="More transactions">
        {query.get('after') && <Link to={`/addresses/${address.address}`}>Newest</Link>}
        {history.next && <Link to={`/addresses/${address.address}?after=${history.next}`}>Older</Link>}
      </nav>
    </main>
  );
}
