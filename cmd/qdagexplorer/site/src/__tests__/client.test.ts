import { ApiError, BlockSummary, getFrom, parse } from "../client/api";
import { labelsFor, ticksFor } from "../client/Chart";
import { formatAge, formatCoins, formatCompact, formatHashrate, formatShare, shorten } from "../client/format";
import { DagPicture, stepFor } from "../client/LiveDag";
import { everyDay } from "../client/routes/Address";
import { cleanHex, numberOf, stacksOf } from "../client/scripts";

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

it('puts blocks of the same DAA score in different lanes and follows the chain', () => {
  const picture = new DagPicture(14);
  picture.add(block('a', 100), 1100);
  picture.add(block('b', 100), 1110);
  picture.add(block('c', 110), 2100);
  const lanes = ['a', 'b', 'c'].map((hash) => picture.blocks.get(hash)!.lane);
  expect(lanes[0]).not.toBe(lanes[1]);
  expect(lanes[2]).toBe(0);

  picture.change({ removed: [], added: [{ hash: 'c', blueScore: 3, merged: [{ hash: 'a', isRed: false }, { hash: 'b', isRed: true }] }] });
  expect(picture.blocks.get('c')!.block.isChainBlock).toBe(true);
  expect(picture.blocks.get('b')!.block).toMatchObject({ isMerged: true, isRed: true });
  picture.change({ removed: ['c'], added: [] });
  expect(picture.blocks.get('c')!.block.isChainBlock).toBe(false);

  const [x, y] = picture.position(picture.blocks.get('c')!, picture.scoreAt(2100), 800, 200);
  expect(picture.at(x + 3, y - 3, 2100, 800, 200)?.hash).toBe('c');
  expect(picture.at(x + 100, y, 2100, 800, 200)).toBeUndefined();
  // Without new blocks the picture stops instead of running empty
  expect(picture.scoreAt(1e9)).toBe(110);
});

it('puts a block to the right of its parents whatever its timestamp and blue score say', () => {
  const picture = new DagPicture(14);
  picture.add(block('parent', 100, { timestamp: 9000, blueScore: 90 }), 1000);
  picture.add(block('child', 101, { timestamp: 2000, blueScore: 80, parents: ['parent'] }), 1100);
  const [parent, child] = ['parent', 'child'].map((hash) => picture.position(picture.blocks.get(hash)!, picture.scoreAt(1100), 800, 200)[0]);
  expect(child - parent).toBeCloseTo(14);
});

it('draws a chain as a straight line that only parallel blocks leave', () => {
  for (const blocksPerSecond of [0.02, 1, 10, 100]) {
    const picture = new DagPicture(stepFor(blocksPerSecond));
    for (let score = 100; score < 120; score++) picture.add(block(`${score}`, score), 0);
    picture.add(block('parallel', 119), 0);
    const lanes = [...picture.blocks.values()].map(({ lane }) => lane);
    expect(new Set(lanes.slice(0, 20))).toEqual(new Set([0]));
    expect(lanes[20]).not.toBe(0);
  }
});

it('moves smoothly to a new block, and stays while the visitor points at one', () => {
  const picture = new DagPicture(14);
  picture.add(block('a', 100), 0, false);
  expect(picture.scoreAt(0)).toBe(100);
  picture.add(block('b', 110), 0);
  const early = picture.scoreAt(100);
  expect(early).toBeGreaterThan(100);
  expect(early).toBeLessThan(105);
  picture.frozenAt = early;
  expect(picture.scoreAt(60_000)).toBe(early);
  picture.frozenAt = undefined;
  expect(picture.scoreAt(60_016)).toBeLessThan(105);
  expect(picture.scoreAt(70_000)).toBeCloseTo(110);
});
