import { Fragment, ReactNode } from "react";
import { Helmet } from "react-helmet-async";
import { Link } from "react-router";
import { addressKinds } from "../addressKinds";
import { ApiError, Emission, Get, Network } from "../api";
import { formatNumber, plural } from "../format";
import { Coins, PageHead, State, Table } from "../parts";
import { useSite } from "../site";
import { networkArticles } from "../wikiNetwork";

interface Scheme { name: string; key: number; signature: number; signatureScript: number; outputScript: number; isSafe: boolean }
/** Sizes in bytes. The scripts are those of the wallet's usual address of each kind. A signature has one byte more for its type. */
const schemes: Scheme[] = [
  { name: 'Schnorr', key: 32, signature: 64, signatureScript: 66, outputScript: 34, isSafe: false },
  { name: 'ECDSA', key: 33, signature: 64, signatureScript: 66, outputScript: 35, isSafe: false },
  { name: 'ML-DSA-44', key: 1312, signature: 2420, signatureScript: 3739, outputScript: 37, isSafe: true },
  { name: 'ML-DSA-65', key: 1952, signature: 3309, signatureScript: 5268, outputScript: 37, isSafe: true },
  { name: 'ML-DSA-87', key: 2592, signature: 4627, signatureScript: 7226, outputScript: 37, isSafe: true },
];

type Scripts = Pick<Scheme, 'signatureScript' | 'outputScript'>;

/** The bytes of a payment with one input and equal outputs, as util/txmass counts them. */
export const sizeOf = ({ signatureScript, outputScript }: Scripts, outputs = 1) => 94 + 52 + signatureScript + outputs * (18 + outputScript);

/** The mass of the same payment. */
export const massOf = (scripts: Scripts, outputs = 1) => sizeOf(scripts, outputs) + outputs * 10 * (2 + scripts.outputScript) + 1000;

/** The most mass that nodes accept and pass on in one transaction: mempool.MaximumStandardTransactionMass. */
const maxPaymentMass = 100_000;

/** How many coins one payment can spend. TestCoinsPerPayment in cmd/qdagwallet/daemon/server checks the same numbers. */
export const coinsPerPayment = (outputs: number) => schemes.map((scheme) => {
  const oneCoin = 52 + scheme.signatureScript + 1000;
  return Math.floor((maxPaymentMass - (massOf(scheme, outputs) - oneCoin)) / oneCoin);
});

export const paymentsPerBlock = (maxBlockMass: number, outputs = 1) => (
  schemes.map((scheme) => {
    const [size, mass] = [sizeOf(scheme, outputs), massOf(scheme, outputs)];
    const count = Math.floor(maxBlockMass / mass);
    return { name: scheme.name, size, mass, count, blockSize: count * size };
  })
);

export interface Article { path: string; title: string; summary: string; View: (props: { network: Network; emission?: Emission[] }) => ReactNode }

const Starts = ({ starts }: { starts: string[] }) => <>{starts.map((start, index) => <span key={start}>{index > 0 && ', '}<code>{start}</code></span>)}</>;

const explorerArticles: Article[] = [
  {
    path: 'blocks', title: 'Blocks and the DAG', summary: 'Why many blocks exist side by side, and what the colors mean.',
    View: ({ network }) => (
      <>
        <p>This network aims for {plural(network.blocksPerSecond, 'block')} a second. At that speed miners often find blocks at the same time, before they have heard of each other’s. A blockchain would throw all but one of them away. Here every block names all the newest blocks its miner knew as its parents, so parallel blocks stay and count. The result is not a chain but a DAG, a graph in which every link goes back in time.</p>
        <h2>The selected chain</h2>
        <p>The nodes still need one order for all blocks. For every block, the DAGKnight rules choose one of its parents as the selected parent. Following those from the newest block back to the first gives the selected chain. Each block in it merges the parallel blocks that the chain had not reached yet, and that puts all of them in order.</p>
        <h2>Colors</h2>
        <dl className="terms">
          <dt><State state="chain" /></dt><dd>The block is part of the selected chain.</dd>
          <dt><State state="merged" /></dt><dd>A parallel block that a chain block merged. It is also called blue.</dd>
          <dt><State state="red" /></dt><dd>A merged block that is less well connected to the others than the rules allow for a blue one. This is common and no error: its transactions count, but its reward goes to the miner of the block that merged it.</dd>
          <dt><State state="new" /></dt><dd>No chain block has merged it yet. That usually takes less than a second.</dd>
        </dl>
        <h2>The picture on the front page</h2>
        <p>The gold line is the selected chain. Blocks above each other are parallel: none of them was built on another. The lines go from each block to its parents.</p>
        <h2>Scores</h2>
        <dl className="terms">
          <dt>Blue score</dt><dd>How many blue blocks came before a block. The explorer counts confirmations with it.</dd>
          <dt>DAA score</dt><dd>How many blocks of any color came before it. It is the network’s clock, for the difficulty and the mining reward among others.</dd>
        </dl>
      </>
    ),
  },
  {
    path: 'transactions', title: 'Transactions', summary: 'Inputs, outputs, confirmations, and what the states mean.',
    View: ({ network }) => (
      <>
        <p>A transaction spends coins and makes new ones. Its inputs each point to an output of an earlier transaction, which has to be spent whole. Its outputs say who gets how much. What is left over goes back to the sender in an output of its own, the change, and what no output takes is the fee.</p>
        <h2>States</h2>
        <dl className="terms">
          <dt>Waiting to be mined</dt><dd>Nodes know the transaction, but it is in no block yet.</dd>
          <dt>Accepted</dt><dd>It is in a block that the selected chain has merged, and its coins have moved.</dd>
          <dt>Not accepted</dt><dd>It is in a block, but has not counted so far. Either the block was mined a moment ago, or another transaction spent the same coins first.</dd>
        </dl>
        <p>The same transaction can be in several parallel blocks. It counts once.</p>
        <h2>Confirmations</h2>
        <p>They count the blue blocks in the selected chain’s past since it accepted a transaction, so they say how much work is on top of it. The more there are, the harder it is to undo. With {plural(network.blocksPerSecond, 'block')} a second they grow fast, so compare the time that has passed and not their number with those of slower networks.</p>
        <h2>Mining rewards</h2>
        <p>The first transaction of every block pays the miners of the blocks it merges, and has no inputs. Coins from it can be spent after {formatNumber(network.coinbaseMaturity + network.inputMinAge)} more blocks.</p>
        <h2>Units</h2>
        <p>One {network.ticker} is 100,000,000 sompi. The API gives all amounts in sompi.</p>
      </>
    ),
  },
  {
    path: 'addresses', title: 'Addresses', summary: 'What the start of an address says about its signature.',
    View: ({ network }) => (
      <>
        <p>Every address starts with <code>{network.addressPrefix}:</code>. The two characters after it tell what kind of address it is, and so which signature spends its coins.</p>
        <Table caption="How addresses start" empty="" columns={['After the colon', 'Signature', 'What the address holds']}
          rows={addressKinds.map(({ version, starts, signature, holds }) => ({ key: String(version), cells: [<Starts starts={starts} />, signature, holds] }))} />
        <p>For example, <code>{network.addressPrefix}:qs…</code> is an ML-DSA-44 address. The second character varies because it also has the first bits of the key or hash.</p>
        <h2>Key or hash</h2>
        <p>An address with a public key shows that key as soon as someone pays to it. So does one with a whole multisig script. An address with a hash keeps the key hidden until its coins are spent for the first time. That matters for Schnorr and ECDSA, where a large quantum computer could work out the private key from the public one. With ML-DSA no way to do that is known. See <Link to="/wiki/signatures">Signatures</Link>.</p>
        <h2>Get an address in the wallet</h2>
        <p>With the wallet’s daemon running, its command <code>new-address</code> makes an address, and <code>--address-type</code> chooses the kind:</p>
        <dl className="terms">
          <dt><code>p2pk</code></dt><dd>Schnorr. In a wallet that was created with <code>--ecdsa</code> it is ECDSA.</dd>
          <dt><code>p2pkh</code></dt><dd>The same signature, with the hash of the key.</dd>
          <dt><code>mldsa44</code>, <code>mldsa65</code>, <code>mldsa87</code></dt><dd>ML-DSA of that level. <code>mldsa87</code> is the default.</dd>
        </dl>
      </>
    ),
  },
  {
    path: 'signatures', title: 'Signatures', summary: 'Schnorr, ECDSA and the three levels of ML-DSA compared.',
    View: () => (
      <>
        <p>A signature proves that the owner of the coins agrees to a payment. The network accepts five kinds, side by side. One transaction can have inputs with different ones, and coins can move between them at any time.</p>
        <Table caption="Sizes in bytes" empty="" columns={['Signature', '#Public key', '#One signature', '#To spend one coin', 'Against quantum computers']}
          rows={schemes.map(({ name, key, signature, signatureScript, isSafe }) => ({
            key: name, cells: [name, formatNumber(key), formatNumber(signature), formatNumber(signatureScript), isSafe ? 'Secure, as far as known' : 'Not secure'],
          }))} />
        <p>What it takes to spend a coin is the signature and, with ML-DSA, also the public key, because the address has only its hash.</p>
        <h2>Which one to use</h2>
        <p><strong>Schnorr and ECDSA</strong> are small and cheap, for coins that move often. A large enough quantum computer could forge them. None exists today as far as is known.</p>
        <p><strong>ML-DSA</strong> is the standard FIPS 204, made to withstand quantum computers, for coins that stay. ML-DSA-44 is the smallest. ML-DSA-65 and ML-DSA-87 keep a larger margin in case the attacks get better, and cost more. How much more is in <Link to="/wiki/mass">Mass and fees</Link>.</p>
        <h2>Multisig</h2>
        <p>Coins can need the signatures of several keys, such as 2 of 3. With ML-DSA there can be up to 11 keys, all of the same level, and the address holds the hash of a script. The wallet’s Schnorr and ECDSA multisig addresses hold the whole script, so its public keys show as soon as someone pays to it. A transaction’s page here says how many had to sign.</p>
      </>
    ),
  },
  {
    path: 'mass', title: 'Mass and fees', summary: 'How many transactions fit in a block, and what they cost.',
    View: ({ network }) => {
      const payments = paymentsPerBlock(network.maxBlockMass);
      const change = paymentsPerBlock(network.maxBlockMass, 2);
      const [schnorr, largest] = [payments[0], payments[4]];
      const [withChange, withoutChange] = [coinsPerPayment(2), coinsPerPayment(1)];
      return (
        <>
          <p>The room in a block is counted in mass, in grams, and not only in bytes. A block has room for {formatNumber(network.maxBlockMass)} grams. A transaction’s mass is the sum of:</p>
          <ul>
            <li>1 gram for each byte of the transaction,</li>
            <li>10 grams more for each byte of its output scripts, which every node has to keep until the coins are spent,</li>
            <li>1,000 grams for each signature check.</li>
          </ul>
          <Table caption="Payments that fit in one block" empty="" columns={['Signature', '#Mass, 1 output', '#In a block', '#Mass, 2 outputs', '#In a block with change']}
            rows={payments.map(({ name, mass, count }, index) => ({
              key: name, cells: [name, `${formatNumber(mass)} g`, formatNumber(count), `${formatNumber(change[index].mass)} g`, formatNumber(change[index].count)],
            }))} />
          <p>These are for one input, paid to an address of the same kind. An ordinary payment has two outputs: one for the receiver and one for the change. The mining reward has no mass, so a full block shows one transaction more.</p>
          <p>Times {formatNumber(network.blocksPerSecond, 2)} blocks a second, that is the most the network can carry. In practice it is less: not every block is full, and parallel blocks can have the same transactions.</p>
          <h2>Coins in one payment</h2>
          <p>Nodes pass on a transaction only up to {formatNumber(maxPaymentMass)} grams. Every coin it spends needs a signature of its own, so the kind of signature decides how many coins fit:</p>
          <Table caption="Most coins that one payment can spend" empty="" columns={['Signature', '#With change', '#Without change']}
            rows={schemes.map(({ name }, index) => ({
              key: name, cells: [name, formatNumber(withChange[index]), formatNumber(withoutChange[index])],
            }))} />
          <p>A coin here is one amount that you received, such as one payment or one mining reward. If you have many small ones, a large payment can need more of them than fit, and the wallet refuses it. Pay in several smaller payments, or first join the coins with <code>qdagwallet auto-compound</code>. A joined coin can be spent after {formatNumber(network.inputMinAge)} blocks. Multisig coins take more room, so fewer fit.</p>
          <h2>Full blocks in bytes</h2>
          <p>Two blocks can be equally full by mass and still differ in bytes. Filled with one-output payments, a block with ML-DSA-87 is {formatNumber(largest.blockSize / schnorr.blockSize, 1)} times as large as one with Schnorr, although it has fewer transactions:</p>
          <Table caption="Size of a block full of one-output payments" empty="" columns={['Signature', '#Payments', '#Bytes each', '#Block', '#Each second']}
            rows={payments.map(({ name, size, count, blockSize }) => ({
              key: name, cells: [name, formatNumber(count), formatNumber(size), `${formatNumber(blockSize / 1000)} kB`, `${formatNumber(blockSize * network.blocksPerSecond / 1_000_000, 1)} MB`],
            }))} />
          <p>With Schnorr, only {formatNumber(schnorr.size)} of a payment’s {formatNumber(schnorr.mass)} grams are bytes, and most of the rest is the signature check. With ML-DSA-87 it is {formatNumber(largest.size)} of {formatNumber(largest.mass)} grams, nearly all of them the signature and the public key. So blocks full of ML-DSA ask more of a node’s connection and disk, and blocks full of Schnorr have more coins to look up and update.</p>
          <p>The sizes are the ones the nodes use to count mass, without the block’s header and mining reward. What is sent over the network differs a little.</p>
          <h2>Fees</h2>
          <p>Nodes pass on transactions that pay at least 1 sompi for each gram, unless their owners set something else. A payment with ML-DSA-87 and one output then costs <Coins amount={massOf(schemes[4])} />. The fee goes to the miner of the block with the transaction.</p>
        </>
      );
    },
  },
  {
    path: 'scripts', title: 'Scripts', summary: 'The small programs that lock coins.',
    View: () => (
      <>
        <p>Coins are not locked to a name but by a small program, the output script. Whoever spends them shows a second one, the signature script. A node runs the second and then the first, and the payment is valid if the run ends with true.</p>
        <p>The usual output script says: the shown public key has to have this hash, and the signature has to be by that key. Other scripts can ask for several signatures, a waiting time or a secret.</p>
        <h2>Script hashes</h2>
        <p>An output can also have just the hash of a script. The sender then does not need to know the script, and the spender shows it together with what it asks for. ML-DSA multisig addresses work this way.</p>
        <h2>See one run</h2>
        <p>On a transaction’s page, choose “Script” at an input to follow its real scripts step by step. The <Link to="/scripts">script analyzer</Link> does the same with any script you paste.</p>
      </>
    ),
  },
];

interface Data { article?: string; emission?: Emission[] }

const groups: [title: string, articles: Article[]][] = [['Reading the explorer', explorerArticles], ['The network', networkArticles]];
const articles = groups.flatMap(([, group]) => group);

export async function loadWiki(get: Get, { article }: Record<string, string>): Promise<Data> {
  if (article !== undefined && !articles.some(({ path }) => path === article)) throw new ApiError(404, 'The wiki has no such article.');
  return { article, emission: article === 'supply' ? await get<Emission[]>('/info/emission') : undefined };
}

export function Wiki({ data }: { data: Data }) {
  const { network } = useSite().overview;
  const shown = articles.find(({ path }) => path === data.article);
  if (!shown) {
    return (
      <main>
        <Helmet><title>Wiki</title><meta name="description" content={`How ${network.title} works, in short articles.`} /></Helmet>
        <PageHead><h1>Wiki</h1><p>How {network.title} works, and what the numbers in this explorer mean.</p></PageHead>
        {groups.map(([name, group]) => (
          <section key={name}>
            <h2>{name}</h2>
            <ul className="articles">
              {group.map(({ path, title, summary }) => <li key={path}><h3><Link to={`/wiki/${path}`}>{title}</Link></h3><p>{summary}</p></li>)}
            </ul>
          </section>
        ))}
      </main>
    );
  }
  return (
    <main>
      <Helmet><title>{`${shown.title} – Wiki`}</title><meta name="description" content={shown.summary} /></Helmet>
      <PageHead><h1>{shown.title}</h1><p>{shown.summary}</p></PageHead>
      <div className="wiki">
        <nav aria-label="Wiki">
          <Link to="/wiki">All articles</Link>
          {groups.map(([name, group]) => (
            <Fragment key={name}>
              <strong>{name}</strong>
              {group.map(({ path, title }) => <Link key={path} to={`/wiki/${path}`} aria-current={path === shown.path ? 'page' : undefined}>{title}</Link>)}
            </Fragment>
          ))}
        </nav>
        <article><shown.View network={network} emission={data.emission} /></article>
      </div>
    </main>
  );
}
