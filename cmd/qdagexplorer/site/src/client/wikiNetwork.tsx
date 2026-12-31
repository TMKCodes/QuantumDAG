import { Link } from "react-router";
import { formatNumber, formatShare, plural } from "./format";
import { Coins, Facts, Table } from "./parts";
import type { Article } from "./routes/Wiki";
import { useSite } from "./site";

/** How long a number of blocks takes at the rate the network aims for. */
export function timeFor(blocks: number, blocksPerSecond: number): string {
  const seconds = blocks / blocksPerSecond;
  const [amount, unit] = seconds < 100 ? [seconds, 'second'] : seconds < 3600 ? [seconds / 60, 'minute'] : [seconds / 3600, 'hour'];
  const rounded = formatNumber(amount, amount < 10 ? 1 : 0);
  return `${rounded} ${unit}${rounded === '1' ? '' : 's'}`;
}

/** The option that makes the programs run one of QuantumDAG's own networks. */
export const networkOption = (name: string) => (name.endsWith('-mainnet') ? '' : ` --${name.replace('quantumdag-', '')}`);

const shownYears = [1, 2, 3, 5, 10, 20];
const repository = 'https://github.com/TMKCodes/QuantumDAG';

const blocksAndTime = (blocks: number, blocksPerSecond: number) => `${formatNumber(blocks)} blocks, about ${timeFor(blocks, blocksPerSecond)}`;

/** The articles about the network as a whole. */
export const networkArticles: Article[] = [
  {
    path: 'network', title: 'The network in numbers', summary: 'Speed, limits, waiting times and ports.',
    View: ({ network }) => {
      const time = (blocks: number) => blocksAndTime(blocks, network.blocksPerSecond);
      return (
        <>
          <p>{network.title} is a cryptocurrency network without a central operator. Its blocks form a DAG instead of a single chain, miners secure it with proof of work, and its coins can be locked with signatures that are made to withstand quantum computers.{network.isFork && ' It is a fork of QuantumDAG: it has its own ledger and coins, and QuantumDAG’s rules.'}</p>
          <Facts facts={[
            ['Network', network.name], ['Coin', network.ticker], ['Blocks', `${formatNumber(network.blocksPerSecond, 2)} a second`],
            ['Room in a block', `${formatNumber(network.maxBlockMass)} grams`], ['Parents of a block', `Up to ${network.maxBlockParents}`], ['Proof of work', 'HoohashV2'],
            ['Addresses start with', `${network.addressPrefix}:`], ['Port for other nodes', network.p2pPort], ['Port for programs', network.rpcPort],
          ]} />
          <h2>Waiting times</h2>
          <dl className="terms">
            <dt>Mining rewards can be spent</dt><dd>after {time(network.coinbaseMaturity + network.inputMinAge)}</dd>
            <dt>Received coins can be spent</dt><dd>after {time(network.inputMinAge)}</dd>
            <dt>The order of blocks is final</dt><dd>after {time(network.finalityDepth)}</dd>
            <dt>Nodes may delete old blocks</dt><dd>after {time(network.pruningDepth)}</dd>
          </dl>
          <p>What these mean is in <Link to="/wiki/finality">Finality and old blocks</Link>. The network counts blocks and not seconds, so the times are only as exact as the block rate.</p>
          <h2>One set of rules</h2>
          <p>All rules apply from the first block on. There are no upgrades on the way that switch on at a certain height, and all signature types have been valid from the start.</p>
          <p>The first block, which every node has built in, is</p>
          <p className="id">{network.genesisHash}</p>
        </>
      );
    },
  },
  {
    path: 'mining', title: 'Mining', summary: 'How blocks are found, how the difficulty follows, and who is paid.',
    View: ({ network }) => (
      <>
        <p>Miners collect waiting transactions in a block and then search for a number, the nonce, that gives the block a small enough hash. Finding one takes many tries, and checking it takes one. That makes it expensive to rewrite what happened.</p>
        <h2>HoohashV2</h2>
        <p>The proof of work makes a table of 64 by 64 numbers from the block, and sends every try through it with floating-point arithmetic between two rounds of the hash function BLAKE3. The calculation is defined so exactly that every processor and graphics card gets the same result.</p>
        <h2>Difficulty</h2>
        <p>Every block sets the difficulty anew from the last {formatNumber(network.difficultyWindow)} blocks before it, about {timeFor(network.difficultyWindow, network.blocksPerSecond)}. If they came faster than {plural(network.blocksPerSecond, 'block')} a second it rises, and if they came slower it falls.</p>
        <h2>Rewards</h2>
        <p>A block is worth new coins and the fees of its transactions. The next block in the selected chain makes the payment when it merges the block. If it merges the block as blue, the block’s own miner is paid, also when other blocks were found at the same time. If it merges the block as red, the reward goes to the miner of the merging block, and the red block’s miner gets nothing. A fast connection to other nodes makes red blocks less likely.</p>
        <p>The coins can be spent after {blocksAndTime(network.coinbaseMaturity + network.inputMinAge, network.blocksPerSecond)}. The rules for blocks ask for only {formatNumber(network.coinbaseMaturity)}, but nodes accept and pass on a payment only when its coins are {formatNumber(network.inputMinAge)} blocks older than that, and the wallet waits as long. This protects payments from a change in the order of the newest blocks. How many new coins a block makes is in <Link to="/wiki/supply">Coin supply</Link>.</p>
        <p>Every reward is a coin of its own, and one payment can spend only a limited number of them, fewest at an ML-DSA-87 address, the wallet’s default. To pay more at once, join the rewards first. The limit for each kind of address is in <Link to="/wiki/mass">Mass and fees</Link>.</p>
        <h2>Start mining</h2>
        <p>You need a node, an address and a miner. See <Link to="/wiki/node">Run a node</Link>. The CPU miner is part of the software. For graphics cards and other stratum miners there is a stratum bridge, which runs next to the node and pays each miner’s own address.</p>
      </>
    ),
  },
  {
    path: 'supply', title: 'Coin supply', summary: 'How many new coins blocks make, year by year.',
    View: ({ network, emission }) => {
      const { overview } = useSite();
      return (
        <>
          <p>Coins only come from mining. Every block now makes <Coins amount={overview.blockReward} />, and so far there are <Coins amount={overview.supply} decimals={0} />. The reward falls over time, so new coins get fewer and fewer.</p>
          {emission && (
            <Table caption="The plan" empty="" columns={['Year', '#New coins in a block', '#Coins at the end of the year', '#Growth in the year']}
              rows={emission.filter(({ year }) => shownYears.includes(year)).map(({ year, blockReward, supply }) => ({
                key: String(year),
                cells: [year, <Coins amount={blockReward} />, <Coins amount={supply} decimals={0} />,
                  year === 1 ? '–' : formatShare((BigInt(supply) - BigInt(emission[year - 2].supply)).toString(), emission[year - 2].supply)],
              }))} />
          )}
          <p>A year here is the number of blocks that {plural(network.blocksPerSecond, 'block')} a second make in one. If blocks come faster or slower for a time, the dates move with them.</p>
          {!network.isFork && <p>The reward is divided by 1.5 every two years, in yearly steps. No part of it goes to developers.</p>}
        </>
      );
    },
  },
  {
    path: 'finality', title: 'Finality and old blocks', summary: 'When a payment is settled, and why nodes can stay small.',
    View: ({ network }) => (
      <>
        <h2>How safe is a payment?</h2>
        <p>A payment counts as soon as the selected chain accepts it, usually within seconds. The chain’s newest part can still change when other blocks arrive, and each block on top makes that less likely. For a small amount a few seconds may do. For a large one, wait longer.</p>
        <h2>Finality</h2>
        <p>Nodes do not reorganize the selected chain further back than {formatNumber(network.finalityDepth)} blocks, about {timeFor(network.finalityDepth, network.blocksPerSecond)}. What is older stays, even if someone shows up with another chain.</p>
        <h2>Pruning</h2>
        <p>At {plural(network.blocksPerSecond, 'block')} a second, history grows fast. Nodes therefore may delete the contents of blocks that are more than {formatNumber(network.pruningDepth)} blocks deep, about {timeFor(network.pruningDepth, network.blocksPerSecond)}. They keep the list of all unspent coins, so balances are never lost. An archival node keeps the blocks as well, and this explorer has its own index of the history.</p>
        <h2>How a new node catches up</h2>
        <p>It does not need all of history. It downloads a pruning proof, a small set of block headers that shows how much work is behind the network’s chain, then the list of unspent coins, and then the newer blocks in full. A block header has a fingerprint of that list, so the node can check that nobody changed it.</p>
      </>
    ),
  },
  {
    path: 'quantum', title: 'Quantum computers', summary: 'What they threaten, what they do not, and how to protect coins.',
    View: ({ network }) => (
      <>
        <h2>Signatures can be broken</h2>
        <p>Schnorr and ECDSA rely on a problem that is too hard for today’s computers. For a large enough quantum computer it is not: with Shor’s algorithm it could work out a private key from the public key, and spend the coins. No such computer is known to exist, but the change to other signatures takes a network years, so it has to begin before.</p>
        <h2>Which coins are at risk</h2>
        <dl className="terms">
          <dt>The address holds a public key</dt><dd>The key is visible from the first payment on.</dd>
          <dt>The address holds a hash of the key</dt><dd>The key becomes visible when coins are spent. What is still on the address then, or arrives later, is as exposed as with a public key.</dd>
          <dt>The address is an ML-DSA one</dt><dd>The key may be visible. No way is known to get the private key from it, also not with a quantum computer.</dd>
        </dl>
        <p>The start of an address tells which of these it is, see <Link to="/wiki/addresses">Addresses</Link>.</p>
        <h2>Mining and hashes hold up better</h2>
        <p>Against hashes, a quantum computer has Grover’s algorithm. It needs about the square root of the usual number of tries. That is an advantage and not a break, and a 256-bit hash stays far out of reach.</p>
        <h2>Protect your coins</h2>
        <p>Send them to an ML-DSA address, which can be in the same wallet: its ML-DSA keys cannot be worked out from its Schnorr or ECDSA keys. The wallet’s <code>protect</code> command moves all of them at once. {network.title} does not force anyone to move, and has no deadline.</p>
      </>
    ),
  },
  {
    path: 'node', title: 'Run a node', summary: 'Join the network, make a wallet and mine.',
    View: ({ network }) => {
      const option = networkOption(network.name);
      return (
        <>
          <p>A node checks every block and transaction by itself, so you do not need to trust anyone, this explorer included. Anyone can run one.</p>
          {network.isFork ? (
            <>
              <p>{network.title} has its own package with the node, the wallet, the miner and start scripts for them. You get it from the people who run the network. Unpack it and follow <code>START-HERE.txt</code>.</p>
              <p>QuantumDAG’s own programs also work, with the network’s <code>qdag-network.json</code> next to them.</p>
            </>
          ) : (
            <>
              <p>The programs and how to build them are in the <a href={repository} rel="noopener">repository</a>.</p>
              <dl className="terms">
                <dt>1. Start a node</dt><dd><code>qdag{option} --utxoindex</code><br />The wallet needs the index. Add <code>--addpeer=</code> and the address of another node if yours finds none.</dd>
                <dt>2. Create a wallet and start it</dt><dd><code>qdagwallet create{option}</code><br /><code>qdagwallet start-daemon{option}</code><br />The wallet’s recovery words are not shown by themselves. See them with <code>qdagwallet dump-unencrypted-data{option}</code>, write them down and keep them secret: whoever has them has the coins.</dd>
                <dt>3. Get an address, in another terminal</dt><dd><code>qdagwallet new-address{option}</code></dd>
                <dt>4. Mine to it</dt><dd><code>qdagminer{option} --miningaddr=</code>, followed by your address</dd>
              </dl>
            </>
          )}
          <h2>Ports</h2>
          <p>On a public server, open TCP port {network.p2pPort}, so that other nodes can connect to yours. Keep port {network.rpcPort} closed: programs control the node through it, and it asks for no password.</p>
        </>
      );
    },
  },
  {
    path: 'forks', title: 'Forks', summary: 'Networks of their own with the same technology.',
    View: () => {
      const { overview } = useSite();
      return (
        <>
          <p>Anyone can start a separate network with QuantumDAG’s software. Such a fork has its own name, coin, address prefix and rewards, and begins with an empty ledger: balances are not copied.</p>
          <h2>What stays the same</h2>
          <p>Block rate, block size, finality, proof of work and signatures are those of QuantumDAG. The programs are the ordinary ones too. A file next to them, <code>qdag-network.json</code>, tells them which network to run.</p>
          <h2>Why forks do not mix</h2>
          <p>The first block of a fork commits to its rules, and part of that block’s hash is in the network’s name. Nodes only talk to nodes of the same name, so two forks with different rules stay apart even if they are called the same.</p>
          <h2>What a new network needs</h2>
          <p>At the start one computer can mine all of it. That also means that anyone with more computing power can outrun it, so a young network should not hold much value until enough people mine.</p>
          {overview.makesForks && <p>This explorer makes the package for you: <Link to="/create">create a fork</Link>.</p>}
        </>
      );
    },
  },
];
