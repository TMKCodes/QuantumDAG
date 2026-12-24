import { useEffect, useRef, useState } from "react";
import { Helmet } from "react-helmet-async";
import { Link, useLocation, useNavigate } from "react-router";
import { useAnswers } from "./answers";
import { Dag } from "./Dag";
import { definitionFrom, finalSupply, Fork, loadPlatforms, localTime, openFork, Platform } from "./fork";
import { OpenFork } from "./OpenFork";

function ownPlatform(): string {
  const system = navigator.userAgent;
  if (system.includes('Windows')) return 'windows-amd64';
  return system.includes('Mac') ? 'darwin-arm64' : 'linux-amd64';
}

function save(definition: string) {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(new Blob([definition], { type: 'application/json' }));
  link.download = 'qdag-network.json';
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

/** A finished fork. Its address holds the whole network file, see forkPath. */
export const ForkPage = () => {
  const { hash } = useLocation();
  const { clear } = useAnswers();
  const navigate = useNavigate();
  const heading = useRef<HTMLHeadingElement>(null);
  const [fork, setFork] = useState<Fork | null>(null);
  const [platforms, setPlatforms] = useState<Platform[]>([]);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState('');

  useEffect(() => {
    let current = true;
    const load = async () => {
      setFork(null);
      setError('');
      try {
        const definition = definitionFrom(hash);
        if (!definition) throw new Error('This link has no complete fork in it. Copy all of it and try again.');
        const [opened, available] = await Promise.all([openFork(definition), loadPlatforms()]);
        if (!current) return;
        if (opened.problems.length > 0) throw new Error(`The fork in this link is not valid. ${opened.problems[0].message}`);
        setPlatforms(available);
        setFork(opened);
      } catch (problem) {
        if (current) setError((problem as Error).message);
      }
    };
    load();
    window.scrollTo(0, 0);
    return () => { current = false; };
  }, [hash]);
  useEffect(() => { if (fork) heading.current?.focus({ preventScroll: true }); }, [fork]);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(window.location.href);
      setCopied('Link copied.');
    } catch {
      setCopied('The browser did not allow copying. Copy the address of this page instead.');
    }
  };

  if (!fork) {
    return (
      <main className="message">
        <Helmet><title>A QuantumDAG fork</title></Helmet>
        <noscript><p className="error">This page needs JavaScript. Turn it on and reload the page.</p></noscript>
        {error ? <><h1>This fork did not open</h1><p role="alert">{error}</p><OpenFork /><p><Link to="/create">Create a fork</Link></p></> : <p>Opening the fork…</p>}
      </main>
    );
  }
  const own = ownPlatform();
  return (
    <>
      <Helmet><title>{fork.name}</title></Helmet>
      <Dag name={fork.name} done={8} />
      <main>
        <div className="sheet">
          <h1 tabIndex={-1} ref={heading}>{fork.name} is ready</h1>
          <p>Download the package for your system. Unpack it and open <b>START-HERE.txt</b>, which explains how to start or join the network.</p>
          {/* A plain form, so that the browser saves the package without holding it in memory. */}
          <form className="actions" method="post" action="/api/forks/download">
            <input type="hidden" name="definition" value={fork.definition} />
            {platforms.map(({ id, label }) => (
              <button key={id} name="platform" value={id} className={id === own ? 'primary' : 'secondary'}>Download for {label}</button>
            ))}
          </form>
          <p className="hint">Packages are about 50 MB.</p>

          <h2>Invite others</h2>
          <p>This page's address holds the whole network. Everyone who opens it gets packages for {fork.name}, for their own system.</p>
          <div className="actions">
            <button type="button" className="secondary" onClick={copy}>Copy the link</button>
            <button type="button" className="link" onClick={() => save(fork.definition)}>Save qdag-network.json</button>
          </div>
          <p className="hint" role="status">{copied}</p>
          <p>Keep the link or the file: this site stores neither. Answering the questions again makes a different network.</p>

          <dl className="summary">
            <dt>Network</dt><dd>{fork.networkName}</dd>
            <dt>Ticker</dt><dd>{fork.ticker}</dd>
            <dt>Starts</dt><dd>{localTime(fork.startTime)}</dd>
            <dt>Launch bonus</dt><dd>{fork.launchCoins === '0' ? 'None' : `${fork.launchCoins} ${fork.ticker}`}</dd>
            <dt>Coins in the end</dt><dd>{finalSupply(fork)}</dd>
          </dl>
          <button type="button" className="link" onClick={() => { clear(); navigate('/create/name'); }}>Create another fork</button>
        </div>
      </main>
    </>
  );
};
