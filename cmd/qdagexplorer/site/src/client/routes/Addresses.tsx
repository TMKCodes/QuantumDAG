import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { Amount, Get, Holder } from "../api";
import { formatShare } from "../format";
import { AddressLink, Coins, PageHead, Table } from "../parts";

const perPage = 50;
interface Data { addresses: Holder[]; supply: Amount; page: number }

export async function loadAddresses(get: Get, _: Record<string, string>, query: URLSearchParams): Promise<Data> {
  const page = Math.max(1, Math.floor(Number(query.get('page')) || 1));
  return { ...await get<Omit<Data, 'page'>>(`/addresses/top?items_per_page=${perPage}&page=${page}`), page };
}

export function Addresses({ data }: { data: Data }) {
  return (
    <main>
      <Helmet><title>Addresses</title></Helmet>
      <PageHead>
        <h1>Addresses</h1>
        <p>Who holds most coins. One person can have many addresses, and an exchange’s address can hold the coins of many people. The <Link to="/wiki/addresses">start of an address</Link> tells which signature it uses.</p>
      </PageHead>
      <Table caption={data.page > 1 ? `Page ${data.page}` : 'Largest balances'} empty="No address holds coins on this page."
        columns={['#Rank', 'Address', '#Balance', '#Share', '#Since yesterday']}
        rows={data.addresses.map((holder) => ({
          key: String(holder.rank),
          cells: [holder.rank, <AddressLink address={holder.address} tag={holder.tag} />, <Coins amount={holder.balance} />, formatShare(holder.balance, data.supply),
            <Coins amount={(BigInt(holder.balance) - BigInt(holder.yesterdayBalance)).toString()} signed />],
        }))} />
      <p className="hint">Days end at midnight UTC.</p>
      <nav className="pages" aria-label="More addresses">
        {data.page > 1 && <Link to={data.page === 2 ? '/addresses' : `/addresses?page=${data.page - 1}`}>Previous page</Link>}
        {data.addresses.length === perPage && <Link to={`/addresses?page=${data.page + 1}`}>Next page</Link>}
      </nav>
    </main>
  );
}
