import { ReactNode } from "react";
import { Helmet } from "react-helmet-async";
import { Link, matchPath } from "react-router";
import { PageHead } from "../parts";
import { email } from "./Privacy";

/** Raise it whenever one of these pages changes. */
const changed = '31 December 2026';
const repository = 'https://github.com/TMKCodes/QuantumDAG';
const appRepository = 'https://github.com/TMKCodes/QDagMobile';

interface Policy { path: string; title: string; summary: string; View: () => ReactNode }

const Mail = () => <a href={`mailto:${email}`}>{email}</a>;

const policies: Policy[] = [
  {
    path: '/terms', title: 'Terms of use', summary: 'For QuantumDAG Mobile, qdagwallet, the node, this explorer and its API.',
    View: () => (
      <>
        <p>By using these programs and websites you agree to these terms. If you do not agree, do not use them. You must be old enough to enter into an agreement where you live, or have the permission of a parent or guardian.</p>
        <h2>Who provides them</h2>
        <p>Toni Lukkaroinen, Finland, a private person, publishes the programs free of charge and runs explorer.hoosat.fi and the node at hoosat.fi. Nobody owns or controls the network itself.</p>
        <h2>You hold your coins yourself</h2>
        <ul>
          <li>The wallets are programs on your own device. The maintainer never holds your coins or keys, and does not exchange coins, make payments for you or give advice.</li>
          <li>Your recovery phrase is the only way to restore a wallet. Keep it, your password and your device safe. Nobody can restore them for you.</li>
          <li>Check the address, amount and network before you send. A transaction that the network has accepted cannot be cancelled or refunded.</li>
          <li>Fees of the network go to its miners, not to the maintainer.</li>
        </ul>
        <h2>The explorer and its API</h2>
        <ul>
          <li>What they show can be late, incomplete or wrong. Before you rely on a payment, check it with a node of your own.</li>
          <li>Do not overload the explorer or the public node, break into them or get around their limits. Whoever does can be blocked.</li>
          <li>They can change, stop working or be shut down at any time and without notice. If your program or business needs them, run your own.</li>
          <li>Data inside transactions is written by whoever sent them, not by this website. If you find something illegal here, write to <Mail /> with the address of the page and the reason. It can be dealt with on this website, but nobody can remove it from the network.</li>
        </ul>
        <h2>Forks</h2>
        <p>If you create a network with the form on this website, you are responsible for it, for its coin and for following the laws that apply to them. It is not part of QuantumDAG and these terms do not cover it.</p>
        <h2>What you may not do</h2>
        <p>Do not use the programs or websites for crimes, such as fraud, money laundering or evading sanctions, or to harm others. You are responsible for following the laws of your country and for paying your own taxes.</p>
        <h2>Licenses</h2>
        <p>The source code is open. The <a href={`${repository}/blob/master/LICENSE`} rel="noopener">ISC License</a> covers the node, qdagwallet and this explorer, and the <a href={`${appRepository}/blob/main/LICENSE`} rel="noopener">MIT License</a> covers QuantumDAG Mobile. They give you the right to use, change and share the code, and nothing in these terms limits that right.</p>
        <h2>No warranty</h2>
        <p>This is experimental software. It and the websites are provided as they are, free of charge and without a warranty of any kind, also not that they are free of errors, always available or fit for your purpose. Read about the <Link to="/risks">risks</Link> before you use them.</p>
        <h2>Liability</h2>
        <p>As far as the law allows, the maintainer and the other authors are not liable for damage from using the programs or websites, or from not being able to use them. That includes lost coins, keys, data and profits. Nothing here limits liability that the law does not allow to be limited, such as for intent or gross negligence, or the rights you have as a consumer.</p>
        <h2>App stores</h2>
        <p>If you got the app from an app store, the rules of that store apply too. These terms are between you and the maintainer. The store does not provide the app or support for it, and is not responsible for claims about it.</p>
        <h2>Law and disputes</h2>
        <p>The law of Finland applies, and disputes are settled in the courts of Finland. If you are a consumer, you also keep the protection of the law of the country where you live and can go to court there. Please write first, since most things can be solved that way.</p>
        <h2>Privacy</h2>
        <p>The <Link to="/privacy">privacy policies</Link> tell what happens to your data.</p>
      </>
    ),
  },
  {
    path: '/risks', title: 'Risks', summary: 'What can go wrong with a wallet, the coin and the network.',
    View: () => (
      <>
        <p>QuantumDAG is research software. Do not put in more than you can afford to lose.</p>
        <h2>Your wallet</h2>
        <ul>
          <li><strong>A lost recovery phrase means lost coins.</strong> If your device breaks or you remove the app without having the phrase, nobody can get them back.</li>
          <li><strong>Whoever learns the phrase can take everything.</strong> Nobody from QuantumDAG will ever ask for it. Do not type it into a website or send it to anyone.</li>
          <li><strong>A transaction is final.</strong> Coins sent to a wrong address, or to a fraudster, do not come back.</li>
          <li><strong>A device can be infected.</strong> Malware can read keys or replace an address you copied. Compare the address before you send.</li>
          <li><strong>Multisig needs its cosigners.</strong> If too few of them still have their keys, the coins stay locked for good.</li>
        </ul>
        <h2>The coin</h2>
        <ul>
          <li>It can lose all of its value, may never have a market, and may be impossible to sell. Nobody promises a price, a profit or a listing.</li>
          <li>No deposit guarantee or investor compensation scheme covers it.</li>
          <li>Coins of the test networks are worth nothing, and those networks can start again from zero at any time.</li>
          <li>Laws and taxes on crypto-assets differ between countries and can change.</li>
        </ul>
        <p>Nothing on this website is financial, legal or tax advice, or an offer to buy anything.</p>
        <h2>The network</h2>
        <ul>
          <li>The programs can have errors that lose coins or split the network, and its rules can change.</li>
          <li>Someone with enough computing power could reverse recent transactions. Wait longer before you rely on a large payment. See <Link to="/wiki/finality">how final a transaction is</Link>.</li>
        </ul>
        <h2>Quantum computers</h2>
        <ul>
          <li>Coins on Schnorr and ECDSA addresses are not safe from a large quantum computer. The wallets use ML-DSA-87 addresses unless you choose another kind.</li>
          <li>ML-DSA is a published standard, and no practical attack on it is known, but nobody can prove that none will be found.</li>
          <li>The protection is for coins on ML-DSA addresses. It does not cover everything else in the network, such as the connections between nodes. See <Link to="/wiki/quantum">Quantum computers</Link>.</li>
        </ul>
      </>
    ),
  },
  {
    path: '/security', title: 'Security', summary: 'How to report a vulnerability, and how to check what you download.',
    View: () => (
      <>
        <h2>Report a vulnerability</h2>
        <p>Do not write about it in public or open an issue on GitHub before it is fixed, since others could use it to take coins. Write to <Mail />. This covers the wallets, the node, the miner, this website and the public node.</p>
        <p>Tell which program and version it is, how to repeat the problem and what it could lead to. Never send your recovery phrase or private keys, also not when you report a problem with your own wallet.</p>
        <h2>What happens then</h2>
        <p>You get an answer that your report has arrived, and hear how the fix goes. You are credited when it is published, unless you want to stay anonymous. No rewards are paid.</p>
        <h2>When you test</h2>
        <p>Use your own node, wallets and coins, or a network of your own. Do not take coins or data of others, and do not overload or disturb the public network, node or explorer.</p>
        <h2>Which versions get fixes</h2>
        <p>Only the latest release and the newest source code. Older versions are not fixed, so keep your programs up to date.</p>
        <h2>Check what you download</h2>
        <p>Get the programs only from their pages on GitHub: <a href={repository} rel="noopener">node and qdagwallet</a>, <a href={`${appRepository}/releases`} rel="noopener">QuantumDAG Mobile</a>. Each release of the app has a file <code>SHA256SUMS.txt</code> with checksums that you can compare with your files.</p>
        <h2>Not a vulnerability</h2>
        <p>The RPC port of a node asks for no password. That is known: keep it closed to the internet.</p>
      </>
    ),
  },
];

const find = (pathname: string) => policies.find(({ path }) => matchPath(path, pathname));

export const isPolicyPage = (pathname: string): boolean => !!find(pathname);

/** Like the privacy policies these need nothing from the backend, see Privacy.tsx. */
export function Policies({ pathname }: { pathname: string }) {
  const shown = find(pathname);
  if (!shown) return null;
  return (
    <main>
      <Helmet><title>{shown.title}</title><meta name="description" content={shown.summary} /></Helmet>
      <PageHead><h1>{shown.title}</h1><p>{shown.summary}</p></PageHead>
      <div className="wiki">
        <nav aria-label="Policies">
          {policies.map(({ path, title }) => <Link key={path} to={path} aria-current={path === shown.path ? 'page' : undefined}>{title}</Link>)}
          <Link to="/privacy">Privacy</Link>
        </nav>
        <article>
          <shown.View />
          <h2>Contact and changes</h2>
          <p>Write to <Mail />. When something changes, this page changes with it. Last changed on {changed}.</p>
        </article>
      </div>
    </main>
  );
}
