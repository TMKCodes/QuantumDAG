import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { Get, StatsPoint } from "../api";
import { Chart } from "../Chart";
import { formatCompact, formatHashrate, formatNumber, toCoins } from "../format";
import { PageHead } from "../parts";
import { useSite } from "../site";

const ranges = [{ days: 2, name: '2 days' }, { days: 14, name: '2 weeks' }, { days: 90, name: '3 months' }, { days: 730, name: '2 years' }];
const chosen = (query: URLSearchParams) => ranges.find(({ days }) => String(days) === query.get('days')) ?? ranges[0];
const stepOf = (days: number) => (days <= 14 ? 'hour' : 'day');

export const loadStats = (get: Get, _: Record<string, string>, query: URLSearchParams) => {
  const { days } = chosen(query);
  return get<StatsPoint[]>(`/info/stats?days=${days}&step=${stepOf(days)}`);
};

export function Stats({ data, query }: { data: StatsPoint[]; query: URLSearchParams }) {
  const { overview: { network } } = useSite();
  const { days } = chosen(query);
  const unit = stepOf(days);
  const step = unit === 'hour' ? 3_600_000 : 86_400_000;
  const points = (value: (point: StatsPoint) => number) => data.map((point) => ({ time: point.time, value: value(point) }));
  const soFar = `The last ${unit} is not over.`;
  return (
    <main>
      <Helmet><title>Statistics</title></Helmet>
      <PageHead>
        <h1>Statistics</h1>
        <nav className="ranges" aria-label="Time shown">
          {ranges.map((range) => <Link key={range.days} to={`/stats?days=${range.days}`} aria-current={range.days === days ? 'true' : undefined}>{range.name}</Link>)}
        </nav>
      </PageHead>
      <div className="charts">
        <Chart title={`Transactions in an ${unit}`.replace('an day', 'a day')} kind="bars" step={step} points={points(({ transactions }) => transactions)} format={formatCompact} note={`With mining rewards. ${soFar}`} />
        <Chart title="Hashrate" kind="line" step={step} points={points(({ hashrate }) => hashrate)} format={formatHashrate} note="From the blocks’ difficulty, on average." />
        <Chart title={`Blocks in an ${unit}`.replace('an day', 'a day')} kind="bars" step={step} points={points(({ blocks }) => blocks)} format={formatCompact} note={soFar} />
        <Chart title={`Coins in circulation, ${network.ticker}`} kind="line" step={step} points={points(({ supply }) => toCoins(supply))} format={(value, digits) => (digits ? formatCompact(value, digits) : formatNumber(value))} />
        <Chart title="Share of red blocks" kind="line" step={step} points={points(({ blocks, redBlocks }) => (blocks ? (redBlocks / blocks) * 100 : 0))} format={(value, digits) => `${formatCompact(value, digits)}%`}
          note="Red blocks were not connected well with the others when they were mined. Their rewards go to the miners of the blocks that merged them." />
        <Chart title={`Fees in an ${unit}, ${network.ticker}`.replace('an day', 'a day')} kind="bars" step={step} points={points(({ fees }) => toCoins(fees))} format={formatCompact} note={soFar} />
      </div>
    </main>
  );
}
