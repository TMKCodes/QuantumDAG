import { useEffect, useState } from "react";
import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { BlockSummary, Get, Overview, TransactionSummary } from "../api";
import { formatCompact, formatDay, formatHashrate, formatNumber, formatShare, toCoins } from "../format";
import { DagPicture, LiveDag, stepFor } from "../LiveDag";
import { BlockTable, Coins, Facts, Time } from "../parts";
import { browserGet, listen, useSite } from "../site";
import { TransactionTable } from "./Transactions";

const shownBlocks = 8;
const pictureBlocks = 120;

interface Data { blocks: BlockSummary[]; transactions: TransactionSummary[] }

const latestTransactions = async (get: Get) => (await get<{ transactions: TransactionSummary[] }>(`/transactions/latest?limit=${shownBlocks}`)).transactions;

export async function loadHome(get: Get): Promise<Data> {
  const [blocks, transactions] = await Promise.all([get<BlockSummary[]>(`/blocks/latest?limit=${pictureBlocks}`), latestTransactions(get)]);
  return { blocks, transactions };
}

export function Home({ data }: { data: Data }) {
  const site = useSite();
  const { network } = site.overview;
  const [picture] = useState(() => new DagPicture(stepFor(network.blocksPerSecond)));
  const [overview, setOverview] = useState<Overview>(site.overview);
  const [blocks, setBlocks] = useState(data.blocks.slice(0, shownBlocks));
  const [transactions, setTransactions] = useState(data.transactions);
  const [isLive, setLive] = useState(true);

  useEffect(() => {
    const now = Date.now();
    for (const block of data.blocks.toSorted((a, b) => a.daaScore - b.daaScore)) picture.add(block, now, false);
    let newest = data.blocks.slice(0, shownBlocks);
    let isStopped = false;
    // The blocks between the page being made, or the connection being lost, and now
    const fillIn = async () => {
      try {
        const latest = await browserGet<BlockSummary[]>(`/blocks/latest?limit=${pictureBlocks}`);
        if (!isStopped) for (const block of latest.toSorted((a, b) => a.daaScore - b.daaScore)) picture.add(block, Date.now(), false);
      } catch {
        // The picture has a gap then, which moves out of sight
      }
    };
    const stop = listen({
      onBlock: (block) => {
        picture.add(block, Date.now());
        newest = [block, ...newest.filter(({ hash }) => hash !== block.hash)].slice(0, shownBlocks);
      },
      onChain: (event) => {
        picture.change(event);
        const chain = new Set(event.added.map(({ hash }) => hash));
        const merged = new Map(event.added.flatMap((added) => added.merged.map(({ hash, isRed }) => [hash, isRed] as const)));
        newest = newest.map((block) => ({
          ...block,
          isChainBlock: chain.has(block.hash) || (block.isChainBlock && !event.removed.includes(block.hash)),
          isMerged: block.isMerged || merged.has(block.hash),
          isRed: merged.get(block.hash) ?? block.isRed,
        }));
      },
      // Once a second: often enough to read, unlike every block
      onOverview: (value) => { setOverview(value); setBlocks(newest); },
      onOpen: (isOpen) => {
        setLive(isOpen);
        if (isOpen) fillIn();
      },
    });
    const timer = setInterval(async () => {
      if (document.hidden) return;
      try {
        const latest = await latestTransactions(browserGet);
        if (!isStopped) setTransactions(latest);
      } catch {
        // The line above the picture says when the explorer is gone
      }
    }, 1000);
    return () => { isStopped = true; stop(); clearInterval(timer); };
  }, [data, picture]);

  const { index, nextReduction, price } = overview;
  const problem = !isLive ? 'The connection to the explorer is lost. It is trying again.'
    : !index.isAtTip && index.problem ? 'The explorer has lost its node. What you see can be out of date.'
      : !index.isAtTip ? 'The explorer is still reading older blocks, so the newest are missing.' : '';
  return (
    <>
      <Helmet>
        <title>{`${network.title} explorer`}</title>
        <meta name="description" content={`Blocks, transactions and addresses of ${network.title}, live.`} />
      </Helmet>
      <div className="stage">
        <div className="intro">
          <h1>{network.title}, block by block</h1>
          <p role="status" className={problem ? 'problem' : undefined}>
            {problem || <>The newest block is from <Time at={blocks[0]?.timestamp ?? overview.time} />.</>}
          </p>
        </div>
        <LiveDag picture={picture} />
      </div>
      <main>
        <div className="overview">
          <section className="supply-so-far">
            <h2>Coins in circulation</h2>
            <p className="figure"><Coins amount={overview.supply} decimals={0} /></p>
            <svg viewBox="0 0 100 1" preserveAspectRatio="none" aria-hidden="true">
              <rect className="all" width="100" height="1" />
              <rect className="mined" width={Math.min(100, (toCoins(overview.supply) / (toCoins(network.maxSupply) || 1)) * 100)} height="1" />
            </svg>
            <p>{formatShare(overview.supply, network.maxSupply)} of the {formatCompact(toCoins(network.maxSupply))} there will ever be. Every block adds <Coins amount={overview.blockReward} />
              {nextReduction && <>, and from {formatDay(nextReduction.nextHalvingTimestamp * 1000)} it adds {formatNumber(nextReduction.nextHalvingAmount, 8)} {network.ticker}</>}.</p>
          </section>
          <Facts facts={[
            ['Network hashrate', formatHashrate(overview.hashrate)],
            [index.historyStart ? `Transactions since ${formatDay(index.historyStart)}` : 'Transactions', formatNumber(overview.transactions)],
            ['Waiting transactions', formatNumber(overview.mempoolSize)],
            ['Addresses with a history', formatNumber(overview.addresses)],
            ...(price ? [['Price', `$${formatNumber(price, 8)}`] as [string, string]] : []),
          ]} />
        </div>
        <div className="columns">
          <section>
            <BlockTable caption="Newest blocks" blocks={blocks} short />
            <p><Link to="/blocks">All blocks</Link></p>
          </section>
          <section>
            <TransactionTable caption="Newest transactions" transactions={transactions} short />
            <p><Link to="/transactions">All transactions</Link></p>
          </section>
        </div>
      </main>
    </>
  );
}
