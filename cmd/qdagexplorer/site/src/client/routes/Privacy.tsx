import { ReactNode } from "react";
import { Helmet } from "react-helmet-async";
import { Link, matchPath } from "react-router";
import { PageHead } from "../parts";

/** Raise it whenever a policy changes. */
const changed = '31 December 2026';
export const email = 'toni.lukkaroinen@hoosat.fi';

interface Policy { path: string; title: string; summary: string; View: () => ReactNode }

const Chain = () => (
  <>
    <h2>The network is public</h2>
    <p>Every transaction is sent to a public network. Its addresses, amounts and time can be read by anyone, are copied to computers all over the world, and cannot be changed or deleted by anybody. Your name is not in it, but whoever learns that an address is yours can see what it received and sent.</p>
  </>
);

const policies: Policy[] = [
  {
    path: 'mobile-wallet', title: 'QuantumDAG Mobile', summary: 'The wallet app for Android, iOS, computers and the web.',
    View: () => (
      <>
        <p>QuantumDAG Mobile has no accounts, advertising, analytics or trackers, and sends no crash reports. It does not ask for your name, email address or phone number. Your recovery phrase and private keys never leave your device.</p>
        <h2>What stays on your device</h2>
        <ul>
          <li>Your recovery phrase, keys and PIN, in the secure storage of the system. In the web version that is the storage of your browser.</li>
          <li>Your contacts, notes, settings, addresses and transaction history.</li>
        </ul>
        <p>Nobody but you has a copy, so a lost recovery phrase cannot be restored for you.</p>
        <h2>What the app sends</h2>
        <ul>
          <li><strong>To a node:</strong> the addresses of your wallet, to look up balances and history, and the transactions you send. The app starts with a node at hoosat.fi, which is run by the maintainer. You can choose another one, or your own, under Settings, Network.</li>
          <li><strong>To a block explorer:</strong> the addresses and transactions whose history it looks up. On the test network that is explorer.hoosat.fi unless you choose another one or none. See <Link to="/privacy/explorer">the explorer’s policy</Link>.</li>
        </ul>
        <p>Like every server you connect to, these also see your IP address, and could tell that the addresses asked about together belong to one wallet. The connection to the built-in node at hoosat.fi is not encrypted, so your internet provider, or others on the same network, could read those addresses and transactions too. They cannot spend your coins. Your own node avoids this. The logs of the node at hoosat.fi and of explorer.hoosat.fi can contain this, and are deleted after one year at the latest. Nodes and explorers that others run follow their own policies.</p>
        <p>The web version reaches its node through the website that serves it, so that website sees the same.</p>
        <h2>Permissions</h2>
        <dl className="terms">
          <dt>Camera</dt><dd>Scans QR codes. No pictures are kept or sent.</dd>
          <dt>Photos</dt><dd>Reads a QR code from a picture you pick.</dd>
          <dt>Fingerprint or face</dt><dd>Unlocks the app. The system does the check, and the app only learns whether it succeeded.</dd>
          <dt>Internet</dt><dd>Connects to the node and explorer.</dd>
          <dt>Vibration</dt><dd>Gives feedback when you touch something.</dd>
        </dl>
        <h2>Sharing</h2>
        <p>Addresses, reports, contacts and cosigner keys leave the app only when you copy, share or export them, and go where you send them.</p>
        <h2>Deleting your data</h2>
        <p>Remove your wallets in the app, then uninstall it. In a browser, delete the website’s data. Write down your recovery phrase first: without it the coins are lost.</p>
        <Chain />
      </>
    ),
  },
  {
    path: 'cli-wallet', title: 'Command line wallet', summary: 'The program qdagwallet and its daemon.',
    View: () => (
      <>
        <p>qdagwallet runs on your own computer. It has no accounts, analytics or crash reports, and sends nothing to the maintainer.</p>
        <h2>What stays on your computer</h2>
        <ul>
          <li><strong>The keys file:</strong> your recovery phrase and private keys, encrypted with your password, and your public keys, which are not encrypted. Whoever gets the file can find your addresses, but needs the password to spend.</li>
          <li><strong>The daemon’s log files:</strong> what it did, including transaction IDs, amounts and the address of its node.</li>
        </ul>
        <h2>What it sends</h2>
        <p>The daemon asks a node about the addresses of your wallet and gives it the transactions you send. It uses the node on your own computer unless you name another with <code>--rpcserver</code>. Another node sees your IP address and which addresses you ask about, and that connection is not encrypted.</p>
        <h2>Deleting your data</h2>
        <p>Stop the daemon and delete the keys file and the log files. They are in <code>~/.qdagwallet</code> on Linux, and in the folder <code>Qdagwallet</code> of your local application data on Windows. Write down your recovery phrase first: without it the coins are lost.</p>
        <Chain />
      </>
    ),
  },
  {
    path: 'explorer', title: 'Block explorer', summary: 'This website and its API.',
    View: () => (
      <>
        <p>The explorer shows what is public on the network. You need no account. It sets no cookies, and has no advertising, analytics or content from other websites.</p>
        <h2>When you visit</h2>
        <p>A web server has to know your IP address to answer you. It can write a log with the IP address, the time, the page you asked for and the name of your browser. A page’s address can contain what you searched for, such as a wallet address or a script. The same goes for programs that use the API, such as wallets.</p>
        <p>The logs serve only to keep the website working and safe from abuse, which is the legitimate interest that the law asks for. They are deleted after one year at the latest, and are not sold or used to find out who you are.</p>
        <h2>What your browser keeps</h2>
        <p>If you fill in the form that creates a fork, your browser remembers the answers until you close the tab. They are sent to this website to check them and to make the package you download, and are not stored there.</p>
        <h2>What the explorer shows</h2>
        <p>Addresses, balances and transactions come from the public network. Some addresses can have a name, such as that of a mining pool. If a name points to you and you want it gone, ask. What is on the network itself cannot be removed.</p>
        <h2>Other explorers</h2>
        <p>Anyone can run this software. This policy is about explorer.hoosat.fi. Whoever runs it elsewhere is responsible for their own website.</p>
      </>
    ),
  },
  {
    path: 'network', title: 'Network and nodes', summary: 'The public network, and the program qdag that runs a node.',
    View: () => (
      <>
        <p>QuantumDAG is a network of computers that anyone can join. Nobody runs it as a whole, so nobody can collect, change or delete data for all of it.</p>
        <Chain />
        <h2>If you run a node</h2>
        <ul>
          <li>Other nodes see your IP address, port and software version. They pass your address on to further nodes, so that nodes can find each other. Programs that list the nodes of the network can record it too.</li>
          <li>Your node keeps the addresses of other nodes, the network’s recent data and log files on your computer. The logs can contain IP addresses.</li>
          <li>A node can use a SOCKS5 proxy with <code>--proxy</code>, which hides your IP address from the nodes it connects to.</li>
          <li>Whoever may use the RPC port of your node can see what it knows. It has no password, so do not open it to the internet without need.</li>
        </ul>
        <p>The node has no analytics. Two features contact GitHub, and both are off unless you turn them on: <code>--autoupdate</code> looks for new versions, and <code>--autoreport-issues</code> is meant to report update errors with your version and operating system. <a href="https://docs.github.com/site-policy/privacy-policies/github-general-privacy-statement" rel="noopener">GitHub’s privacy statement</a> applies to what it receives.</p>
        <h2>If you use somebody’s node</h2>
        <p>A node that your wallet connects to sees your IP address, the addresses you ask about and the transactions you send. That includes the public node at hoosat.fi, which the maintainer runs. Its logs serve only to keep it working and safe from abuse, and are deleted after one year at the latest.</p>
        <h2>Forks</h2>
        <p>Anyone can start a network of their own with this software. This policy does not cover those.</p>
      </>
    ),
  },
];

const Contact = () => (
  <>
    <h2>Who is responsible</h2>
    <p>Toni Lukkaroinen, Finland, maintains this software and runs explorer.hoosat.fi and the node at hoosat.fi. Write to <a href={`mailto:${email}`}>{email}</a>.</p>
    <h2>Your rights</h2>
    <p>You can ask what personal data there is about you on those servers, have it corrected or deleted, or object to its use. Send the IP address and time in question, since nothing else there points to you. If you are not happy with the answer, you can complain to the data protection authority of your country. In Finland that is the <a href="https://tietosuoja.fi/en" rel="noopener">Data Protection Ombudsman</a>.</p>
    <h2>Children</h2>
    <p>The software and websites are not made for children, and no data is knowingly collected about them.</p>
    <h2>Changes</h2>
    <p>When something changes, this page changes with it. Last changed on {changed}.</p>
  </>
);

/** The page at an address: undefined when it is not about privacy, null when there is no such policy. */
function find(pathname: string): { shown?: Policy } | null | undefined {
  const match = matchPath('/privacy/:policy?', pathname);
  if (!match) return undefined;
  if (!match.params.policy) return {};
  const shown = policies.find(({ path }) => path === match.params.policy);
  return shown ? { shown } : null;
}

export const isPrivacyPage = (pathname: string): boolean => !!find(pathname);

/** Needs nothing from the backend: the wallets and app stores link here, also when the explorer is down. */
export function Privacy({ pathname }: { pathname: string }) {
  const shown = find(pathname)?.shown;
  if (!shown) {
    return (
      <main>
        <Helmet><title>Privacy</title><meta name="description" content="The privacy policies of QuantumDAG’s wallets, block explorer and network." /></Helmet>
        <PageHead><h1>Privacy</h1><p>What QuantumDAG’s programs and websites do with your data. None of them has accounts, advertising or analytics.</p></PageHead>
        <ul className="articles">
          {policies.map(({ path, title, summary }) => <li key={path}><h3><Link to={`/privacy/${path}`}>{title}</Link></h3><p>{summary}</p></li>)}
        </ul>
        <Contact />
      </main>
    );
  }
  return (
    <main>
      <Helmet><title>{`${shown.title} – Privacy policy`}</title><meta name="description" content={`Privacy policy. ${shown.summary}`} /></Helmet>
      <PageHead><h1>{shown.title}: privacy policy</h1><p>{shown.summary}</p></PageHead>
      <div className="wiki">
        <nav aria-label="Privacy policies">
          <Link to="/privacy">All policies</Link>
          {policies.map(({ path, title }) => <Link key={path} to={`/privacy/${path}`} aria-current={path === shown.path ? 'page' : undefined}>{title}</Link>)}
        </nav>
        <article><shown.View /><Contact /></article>
      </div>
    </main>
  );
}
