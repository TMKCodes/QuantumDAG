import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { BlockSummary, Get } from "../api";
import { BlockTable, Following, PageHead } from "../parts";
import { browserGet, useNewest } from "../site";

export const loadBlocks = (get: Get, _: Record<string, string>, query: URLSearchParams) => {
  const before = Number(query.get('before'));
  return get<BlockSummary[]>(`/blocks/latest?limit=50${before > 0 && Number.isSafeInteger(before) ? `&beforeBlueScore=${before}` : ''}`);
};

export function Blocks({ data: first, query }: { data: BlockSummary[]; query: URLSearchParams }) {
  const isNewest = !query.get('before');
  const newest = useNewest(first, () => loadBlocks(browserGet, {}, query), isNewest);
  const { data } = newest;
  // Many blocks can have the last score, and the next page starts below it. Leave those to the next page.
  const last = data[data.length - 1]?.blueScore ?? 0;
  const whole = data.length === 50 && data[0].blueScore > last ? data.filter(({ blueScore }) => blueScore > last) : data;
  const next = whole.length < data.length ? last + 1 : last;
  return (
    <main>
      <Helmet><title>Blocks</title></Helmet>
      <PageHead>
        <h1>Blocks</h1>
        <p>Many blocks are mined at the same time. The selected chain puts them in order: each of its blocks merges the ones around it.</p>
      </PageHead>
      {isNewest && <Following newest={newest} />}
      <BlockTable caption={query.get('before') ? `Blocks below blue score ${Number(query.get('before')).toLocaleString('en-US')}` : 'Newest first'} blocks={whole} />
      <nav className="pages" aria-label="More blocks">
        {query.get('before') && <Link to="/blocks">Newest</Link>}
        {data.length === 50 && next > 0 && <Link to={`/blocks?before=${next}`}>Older</Link>}
      </nav>
    </main>
  );
}
