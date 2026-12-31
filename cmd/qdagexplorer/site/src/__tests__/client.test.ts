import { addressKinds, kindOf } from "../client/addressKinds";
import { ApiError, BlockSummary, getFrom, parse } from "../client/api";
import { labelsFor, ticksFor } from "../client/Chart";
import { formatAge, formatCoins, formatCompact, formatHashrate, formatShare, shorten } from "../client/format";
import { DagPicture } from "../client/LiveDag";
import { everyDay } from "../client/routes/Address";
import { coinsPerPayment, massOf, paymentsPerBlock } from "../client/routes/Wiki";
import { cleanHex, numberOf, stacksOf } from "../client/scripts";
import { networkOption, timeFor } from "../client/wikiNetwork";

it('keeps amounts exact that a number would round', () => {
  expect(parse('{"a": 1710000000000000001, "b": 12, "c": 0.12345678901234567, "d": ":1710000000000000001, \\"1710000000000000001"}'))
    .toEqual({ a: '1710000000000000001', b: 12, c: 0.12345678901234567, d: ':1710000000000000001, "1710000000000000001' });
  expect(formatCoins('1710000000000000001')).toBe('17,100,000,000.00000001');
});

it('formats amounts', () => {
  expect(formatCoins(0)).toBe('0');
  expect(formatCoins(150_000_000)).toBe('1.5');
  expect(formatCoins(-1)).toBe('-0.00000001');
  expect(formatCoins(123_456_789, 4)).toBe('1.2346');
  expect(formatCoins(99_999_999, 0)).toBe('1');
  expect(formatHashrate(163840.6)).toBe('164 kH/s');
  expect(formatHashrate(999_600)).toBe('1 MH/s');
  expect(formatShare('5', 1_000_000)).toBe('under 0.01%');
  expect(formatShare(0, 0)).toBe('0%');
  expect(formatAge(3_700_000)).toBe('1 hour ago');
  expect(formatAge(-5000)).toBe('0 s ago');
  expect(shorten('moon:qra6qdup7rqjrzj656u4p2svw99jyypz')).toBe('moon:qra6qdup…w99jyypz');
});

it('shows an error the way the explorer words it', async () => {
  const get = getFrom('http://127.0.0.1:1');
  await expect(get('/blocks')).rejects.toBeInstanceOf(ApiError);
  await expect(get('/blocks')).rejects.toMatchObject({ status: 502 });
});

it('draws round numbers beside a chart', () => {
  expect(ticksFor(0, 99_300)).toEqual([0, 50_000, 100_000]);
  expect(ticksFor(0, 0)).toEqual([0, 1]);
  const ticks = ticksFor(1000, 1010);
  expect(ticks[0]).toBeLessThanOrEqual(1000);
  expect(ticks[ticks.length - 1]).toBeGreaterThanOrEqual(1010);
  expect(ticks.length).toBeLessThan(8);
});

it('tells the numbers beside a chart apart', () => {
  expect(labelsFor([0, 50_000, 100_000], formatCompact)).toEqual(['0', '50K', '100K']);
  expect(labelsFor([112_500_000, 113_000_000, 113_500_000], formatCompact)).toEqual(['112.5M', '113M', '113.5M']);
  expect(labelsFor([2_500_000_000, 2_500_000_100], formatCompact)).toEqual(['2.5B', '2.5000001B']);
});

it('follows both stacks through a run', () => {
  const step = { script: 0, instruction: 0, altKept: 0, altPushed: [] };
  const stacks = stacksOf([{ ...step, kept: 0, pushed: ['01'] }, { ...step, kept: 1, pushed: ['02', '03'] }, { ...step, kept: 2, pushed: [], altPushed: ['03'] }, { ...step, kept: 1, pushed: ['05'], altKept: 1 }]);
  expect(stacks.map(({ stack }) => stack)).toEqual([[], ['01'], ['01', '02', '03'], ['01', '02'], ['01', '05']]);
  expect(stacks.map(({ alt }) => alt)).toEqual([[], [], [], ['03'], ['03']]);
});

it('reads items as the numbers the engine takes them for', () => {
  expect(['', '05', '81', '80', 'ff00', '0080', 'ffffff7f', 'ffffffff', '0000000001'].map(numberOf)).toEqual([0, 5, -1, 0, 255, 0, 2_147_483_647, -2_147_483_647, undefined]);
  expect(cleanHex(' 0x52 53\n54 ')).toBe('525354');
});

it('fills the days on which a balance did not change', () => {
  const days = [{ date: '2026-01-04', balance: 300_000_000 }, { date: '2026-01-01', balance: 100_000_000 }, { date: '', balance: 0 }];
  expect(everyDay(days, Date.parse('2026-01-05T12:00:00Z')).map(({ value }) => value)).toEqual([1, 1, 1, 3, 3]);
});

const block = (hash: string, daaScore: number, state: Partial<BlockSummary> = {}): BlockSummary => ({
  hash, timestamp: 1000, parents: [], selectedParent: '', blueScore: 1, daaScore, difficulty: 1, txCount: 1, minerAddress: '', minerData: '',
  isMerged: false, isChainBlock: false, isRed: false, ...state,
});

const placeOf = (picture: DagPicture, hash: string) => {
  const { column, lane } = picture.blocks.get(hash)!;
  return { column, lane };
};
/** Two parallel blocks on a, and d on both. */
const diamond = (picture: DagPicture) => {
  picture.add(block('a', 100, { isChainBlock: true }), 0);
  picture.add(block('b', 101, { parents: ['a'], selectedParent: 'a' }), 0);
  picture.add(block('c', 101, { parents: ['a'], selectedParent: 'a' }), 0);
  picture.add(block('d', 103, { parents: ['b', 'c'], selectedParent: 'c' }), 0);
};

it('puts parallel blocks above each other and the chain on a straight line', () => {
  const picture = new DagPicture();
  diamond(picture);
  expect(['a', 'b', 'c', 'd'].map((hash) => placeOf(picture, hash).column)).toEqual([0, 1, 1, 2]);
  // Until the chain is known the first one is in the middle
  expect(placeOf(picture, 'b').lane).toBe(0);
  expect(placeOf(picture, 'c').lane).not.toBe(0);

  picture.change({ removed: [], added: [{ hash: 'c', blueScore: 3, merged: [] }, { hash: 'd', blueScore: 4, merged: [{ hash: 'b', isRed: true }] }] });
  expect(['a', 'c', 'd'].map((hash) => placeOf(picture, hash).lane)).toEqual([0, 0, 0]);
  expect(placeOf(picture, 'b').lane).not.toBe(0);
  expect(picture.blocks.get('b')!.block).toMatchObject({ isMerged: true, isRed: true });

  picture.change({ removed: ['d', 'c'], added: [{ hash: 'b', blueScore: 3, merged: [{ hash: 'c', isRed: false }] }] });
  expect(placeOf(picture, 'b').lane).toBe(0);
  expect(placeOf(picture, 'c').lane).not.toBe(0);
});

it('gives every parallel block a lane of its own', () => {
  const picture = new DagPicture();
  picture.add(block('a', 100, { isChainBlock: true }), 0);
  for (const hash of ['b', 'c', 'd', 'e', 'f']) picture.add(block(hash, 101, { parents: ['a'], selectedParent: 'a' }), 0);
  expect(['b', 'c', 'd', 'e', 'f'].map((hash) => placeOf(picture, hash).lane).toSorted((a, b) => a - b)).toEqual([-2, -1, 0, 1, 2]);
});

it('puts a block to the right of its parents whatever its timestamp and blue score say', () => {
  const picture = new DagPicture();
  picture.add(block('parent', 100, { timestamp: 9000, blueScore: 90 }), 1000);
  picture.add(block('child', 101, { timestamp: 2000, blueScore: 80, parents: ['parent'] }), 1100);
  const [parent, child] = ['parent', 'child'].map((hash) => picture.position(picture.blocks.get(hash)!, picture.columnAt(1100), 800, 200)[0]);
  expect(child).toBeGreaterThan(parent);
});

it('makes room for blocks that arrive after the ones built on them', () => {
  const picture = new DagPicture();
  picture.add(block('a', 100), 0, false);
  picture.add(block('d', 103, { parents: ['c'] }), 0);
  picture.add(block('e', 104, { parents: ['d'] }), 0);
  picture.add(block('b', 101, { parents: ['a'] }), 0, false);
  picture.add(block('c', 102, { parents: ['b'] }), 0, false);
  expect(['a', 'b', 'c', 'd', 'e'].map((hash) => placeOf(picture, hash).column)).toEqual([0, 1, 2, 3, 4]);
});

it('forgets old blocks also when nothing is drawn', () => {
  const picture = new DagPicture();
  for (let i = 0; i < 1500; i++) picture.add(block(`${i}`, i, { parents: i ? [`${i - 1}`] : [] }), 0);
  expect(picture.blocks.size).toBe(1000);
  picture.add(block('0', 0), 0, false);
  expect(picture.blocks.has('0')).toBe(false);
  expect(placeOf(picture, '1499').column).toBe(1499);
});

it('finds the block at a place', () => {
  const picture = new DagPicture();
  diamond(picture);
  const [x, y] = picture.position(picture.blocks.get('d')!, picture.columnAt(0), 800, 200);
  expect(picture.at(x + 3, y - 3, 0, 800, 200)?.hash).toBe('d');
  expect(picture.at(x + 100, y, 0, 800, 200)).toBeUndefined();
});

it('moves smoothly to a new block, and stays while the visitor points at one', () => {
  const picture = new DagPicture();
  picture.add(block('a', 100), 0, false);
  expect(picture.columnAt(0)).toBe(0);
  for (let i = 1; i <= 10; i++) picture.add(block(`${i}`, 100 + i, { parents: [i === 1 ? 'a' : `${i - 1}`] }), 0);
  const early = picture.columnAt(100);
  expect(early).toBeGreaterThan(0);
  expect(early).toBeLessThan(5);
  picture.frozenAt = early;
  expect(picture.columnAt(60_000)).toBe(early);
  picture.frozenAt = undefined;
  expect(picture.columnAt(60_016)).toBeLessThan(5);
  // Without new blocks the picture stops instead of running empty
  expect(picture.columnAt(1e9)).toBeCloseTo(10);
});

it('tells the kind of an address from its start', () => {
  const kinds = ['quantumdagsim:qqychtptuqn9ctutn3knwn6l5c7q2lu033w34w4lqn4kjfvzecf7glp8mnwrl', 'quantumdagsim:qyp74rw2dclqvykkpt37vhvevxsz84f2yd7tw8lmywchhl2mwtag8wstz7gmhqy',
    'quantumdagtest:qs46q3dr7cm065utzwykkt3ul33ch5vhlrm97r7ngt9ar6yq7lplqyuw5gvx9', 'quantumdagtest:q4gsqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq2ya9hd7d',
    'quantumdagtest:qm5c2mnpgj7twgnycxs5jtunqyjw2nvu04zyd6c2rlp8hhqf3mzt6ky0m4dvz'].map((address) => kindOf(address)?.signature);
  expect(kinds).toEqual(['Schnorr', 'ECDSA', 'ML-DSA-44', 'ML-DSA-65', 'ML-DSA-87']);
  expect(kindOf('')).toBeUndefined();
  const starts = addressKinds.flatMap((kind) => kind.starts);
  expect(new Set(starts).size).toBe(starts.length);
  expect(addressKinds.find(({ version }) => version === 4)!.starts).toEqual(['qs', 'q3', 'qj', 'qn']);
});

it('weighs payments as the node does', () => {
  // From transactions that were signed and weighed with util/txmass
  expect(paymentsPerBlock(700_000).map(({ mass, count }) => [mass, count])).toEqual([[1624, 431], [1635, 428], [5330, 131], [6859, 102], [8817, 79]]);
  expect(paymentsPerBlock(700_000).map(({ size, blockSize }) => [size, blockSize]))
    .toEqual([[264, 113_784], [265, 113_420], [3940, 516_140], [5469, 557_838], [7427, 586_733]]);
  // One of the testnet's, with change
  expect(massOf({ signatureScript: 3739, outputScript: 37 }, 2)).toBe(5775);
});

it('tells how long blocks take, and which option a network needs', () => {
  expect([200, 2640, 36_000, 97_682].map((blocks) => timeFor(blocks, 10))).toEqual(['20 seconds', '4.4 minutes', '1 hour', '2.7 hours']);
  expect(['quantumdag-mainnet', 'quantumdag-testnet'].map(networkOption)).toEqual(['', ' --testnet']);
});

test('the wiki knows how many coins one payment can spend', () => {
  expect(coinsPerPayment(2)).toEqual([88, 88, 20, 15, 11]);
  expect(coinsPerPayment(1)).toEqual([88, 88, 20, 15, 12]);
});
