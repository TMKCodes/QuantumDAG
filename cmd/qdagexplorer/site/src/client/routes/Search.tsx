import { Helmet } from "react-helmet-async";

export const loadSearch = async () => null;

/** The server sends everybody on whose search finds something, so this page is for the others. */
export function Search({ query }: { query: URLSearchParams }) {
  const text = query.get('q')?.trim();
  return (
    <main className="message">
      <Helmet><title>Nothing found</title></Helmet>
      <h1>{text ? 'Nothing found' : 'What are you looking for?'}</h1>
      {text && <p>There is no block, transaction, address or blue score “{text.slice(0, 100)}”.</p>}
      <p>Enter the whole hash of a block or a transaction, a whole address, or a blue score. A transaction that was sent a moment ago can take some seconds to appear.</p>
    </main>
  );
}
