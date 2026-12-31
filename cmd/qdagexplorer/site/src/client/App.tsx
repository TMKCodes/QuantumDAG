import { FormEvent, useEffect, useRef, useState } from "react";
import { Helmet } from "react-helmet-async";
import { Link, NavLink, useLocation } from "react-router";
import { Overview } from "./api";
import { AnswersProvider } from "./fork/answers";
import { isForkPage } from "./fork/fork";
import { ForkPages } from "./fork/ForkPages";
import { formatDay } from "./format";
import { loadPage, Shown, viewOf } from "./pages";
import { isPolicyPage, Policies } from "./routes/Policies";
import { isPrivacyPage, Privacy } from "./routes/Privacy";
import { browserGet, SiteProvider, useNow } from "./site";

const titles: Record<number, string> = { 400: 'That does not look right', 404: 'Not found', 503: 'The explorer is not ready' };

/** The same as in public/icon.svg, without its background. */
const Mark = () => (
  <svg viewBox="0 0 32 32" aria-hidden="true">
    <path d="M7 16h18M7 16 16 6l9 10M7 16l9 10 9-10" fill="none" stroke="#8297ff" strokeWidth="2"/>
    <rect x="3" y="12" width="8" height="8" rx="2" fill="#ffc83d"/>
    <rect x="21" y="12" width="8" height="8" rx="2" fill="#ffc83d"/>
    <rect x="12" y="3" width="8" height="8" rx="2" fill="#8297ff"/>
    <rect x="12" y="21" width="8" height="8" rx="2" fill="#ff6a93"/>
  </svg>
);

function Header({ overview }: { overview: Overview | null }) {
  const search = (event: FormEvent<HTMLFormElement>) => {
    if (!new FormData(event.currentTarget).get('q')?.toString().trim()) event.preventDefault();
  };
  return (
    <header>
      <Link to="/" className="site-name"><Mark />{overview ? `${overview.network.title} explorer` : 'Explorer'}
        {/* QuantumDAG's test networks, whose coins are worth nothing */}
        {overview && !overview.network.isFork && !overview.network.name.endsWith('mainnet') && <small> {overview.network.name.replace('quantumdag-', '')}</small>}
      </Link>
      <nav aria-label="Main">
        <NavLink to="/blocks">Blocks</NavLink>
        <NavLink to="/transactions">Transactions</NavLink>
        <NavLink to="/addresses">Addresses</NavLink>
        <NavLink to="/stats">Statistics</NavLink>
        <NavLink to="/scripts">Scripts</NavLink>
        <NavLink to="/wiki">Wiki</NavLink>
        {overview?.makesForks && <NavLink to="/create">Create a fork</NavLink>}
      </nav>
      {/* A plain form: the server knows where to go, also for browsers without JavaScript. */}
      <form action="/search" role="search" onSubmit={search}>
        <input type="search" name="q" aria-label="Search for a hash, address or blue score" placeholder="Hash, address or score" autoComplete="off" spellCheck={false} maxLength={500} />
        <button>Search</button>
      </form>
    </header>
  );
}

function Footer({ overview }: { overview: Overview | null }) {
  return (
    <footer>
      {overview && <p>Network {overview.network.name}</p>}
      {overview && overview.index.historyStart > 0 && (
        <p>This explorer has the network’s history since {formatDay(overview.index.historyStart)}. Balances include what came before.</p>
      )}
      <p>
        <a href="/api/docs">API</a>
        {!overview?.network.isFork && <> <Link to="/terms">Terms</Link> <Link to="/privacy">Privacy</Link> <Link to="/risks">Risks</Link> <Link to="/security">Security</Link></>}
        {overview && /^https?:\/\//.test(overview.network.website) && <> <a href={overview.network.website} rel="noopener">{overview.network.title}’s website</a></>}
      </p>
    </footer>
  );
}

export default function App({ first }: { first: Shown }) {
  const location = useLocation();
  const url = location.pathname + location.search;
  const [shown, setShown] = useState(first);
  const [attempt, setAttempt] = useState(0);
  const now = useNow(first.time);
  const lastUrl = useRef(url);
  const canFork = !!shown.overview?.makesForks;
  const isFork = canFork && isForkPage(location.pathname);
  const isLoading = !isFork && shown.url !== url;
  // Stays in sight, with the fork in its hash, while the explorer's page after it loads
  const forkLocation = useRef(location);
  if (isFork) forkLocation.current = location;

  useEffect(() => {
    if (lastUrl.current === url && attempt === 0) return undefined;
    lastUrl.current = url;
    if (isFork) {
      setShown((before) => ({ url, time: before.time, overview: before.overview }));
      window.scrollTo(0, 0);
      return undefined;
    }
    let isCurrent = true;
    loadPage(browserGet, url).then((page) => {
      if (!isCurrent) return;
      setShown(page);
      window.scrollTo(0, 0);
    });
    return () => { isCurrent = false; };
  }, [url, attempt]);

  const view = viewOf(shown.url);
  const isForkShown = isFork || (canFork && isForkPage(new URL(shown.url, 'http://site').pathname));
  const shownPath = new URL(shown.url, 'http://site').pathname;
  const isPrivacyShown = !isForkShown && !shown.problem && isPrivacyPage(shownPath);
  const isPolicyShown = !isForkShown && !shown.problem && isPolicyPage(shownPath);
  const isPreparing = !isForkShown && !isPrivacyShown && !isPolicyShown && !!shown.overview && !shown.overview.index.isReady && shown.problem?.status !== 404;
  useEffect(() => {
    if (!isPreparing) return undefined;
    const timer = setInterval(() => setAttempt((count) => count + 1), 5000);
    return () => clearInterval(timer);
  }, [isPreparing]);
  return (
    <div aria-busy={isLoading} className={isLoading ? 'loading' : undefined}>
      <Header overview={shown.overview} />
      {isForkShown ? <AnswersProvider><ForkPages location={forkLocation.current} /></AnswersProvider> : isPrivacyShown ? <Privacy pathname={shownPath} /> : isPolicyShown ? <Policies pathname={shownPath} /> : isPreparing ? (
        <main className="message">
          <Helmet><title>Not ready yet</title></Helmet>
          <h1>Not ready yet</h1>
          <p>The explorer is waiting for its node to catch up with the network, or reading what the node has. This page opens by itself when that is done.</p>
        </main>
      ) : shown.problem || !shown.overview || !view ? (
        <main className="message">
          <Helmet><title>{titles[shown.problem?.status ?? 0] ?? 'Something went wrong'}</title></Helmet>
          <h1>{titles[shown.problem?.status ?? 0] ?? 'Something went wrong'}</h1>
          <p>{shown.problem?.message}</p>
          {(shown.problem?.status ?? 500) >= 500 && <p><button type="button" onClick={() => setAttempt(attempt + 1)}>Try again</button></p>}
        </main>
      ) : (
        <SiteProvider value={{ overview: shown.overview, now }}>
          <view.View key={shown.url} data={shown.data} query={view.query} />
        </SiteProvider>
      )}
      <Footer overview={shown.overview} />
    </div>
  );
}
