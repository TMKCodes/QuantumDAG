import { jest } from "@jest/globals";
import fs from "node:fs";
import http, { RequestListener, Server } from "node:http";
import { AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { createHandler, embed } from "../server/handler";

const servers: Server[] = [];
const listen = async (listener: RequestListener): Promise<URL> => {
  const server = http.createServer(listener);
  servers.push(server);
  await new Promise<void>((resolve) => { server.listen(0, '127.0.0.1', resolve); });
  return new URL(`http://127.0.0.1:${(server.address() as AddressInfo).port}`);
};

const hash = 'ab'.repeat(32);
const address = 'moon:qra6qdup7rqjrzj656u4p2svw99jyypz4y9ae4udqesavgp84mgszp4cx73wr';
const note = `</script><script>alert(1)</script> href='evil.js' 1710000000000000001`;
const summary = { hash, parents: [], selectedParent: '', blueScore: 7, daaScore: 7, timestamp: 1000, difficulty: 1, txCount: 1, minerAddress: address, minerData: note, isMerged: true, isChainBlock: true, isRed: false };
const transaction = {
  transaction_id: hash, is_accepted: true, confirmations: 3, fee: 5, is_coinbase: false, block_hash: [hash],
  inputs: [{ index: 0, previous_outpoint_hash: hash, previous_outpoint_index: 1, previous_outpoint_address: address, previous_outpoint_amount: 150_000_005 }],
  outputs: [{ index: 0, amount: 150_000_000, script_public_key: '20', script_public_key_address: address }],
};
const answers: Record<string, string> = {
  '/info/overview': `{"network":{"name":"moonshot-1","title":"Moonshot","ticker":"MOON","website":"javascript:alert(1)","addressPrefix":"moon","blocksPerSecond":10,"maxSupply":1710000000000000001},
    "blueScore":7,"daaScore":7,"time":1000,"hashrate":1000,"supply":1710000000000000001,"blockReward":500000000,"blocks":7,"transactions":1,"addresses":1,"mempoolSize":0,
    "nextReduction":null,"price":null,"index":{"isReady":true,"isAtTip":true,"problem":"","historyStart":86400000}}`,
  '/blocks/latest': JSON.stringify([summary]),
  '/transactions/latest': JSON.stringify({ transactions: [{ transaction_id: hash, time: 1000, amount: 150_000_000, fee: 5, inputs: 1, outputs: 1, confirmations: 3, is_coinbase: false },
    { transaction_id: "0".repeat(64), time: 1000, amount: 500_000_000, fee: 0, inputs: 0, outputs: 1, confirmations: 3, is_coinbase: true }], next: '' }),
  [`/blocks/${hash}`]: JSON.stringify({
    header: { version: 1, timestamp: 1000, bits: 1, nonce: '1', daaScore: 7, blueScore: 7, blueWork: '1', parents: [], hashMerkleRoot: '', acceptedIdMerkleRoot: '', utxoCommitment: '', pruningPoint: hash },
    verboseData: { hash, difficulty: 1, selectedParentHash: '', transactionIds: [hash], childrenHashes: [], mergeSetBluesHashes: [], mergeSetRedsHashes: [], isChainBlock: true },
    explorer: { mergedBy: hash, isRed: false, confirmations: 3, minerAddress: address, minerData: note },
  }),
  '/transactions/search': JSON.stringify([transaction]),
  [`/transactions/${hash}`]: JSON.stringify(transaction),
  '/addresses/top': JSON.stringify({ addresses: [{ rank: 1, address, tag: 'Pool', balance: 300, yesterdayBalance: 400 }], supply: 600 }),
  [`/addresses/${address}`]: JSON.stringify({ address, type: 'pubkey', tag: '', balance: 300, coins: 1, transactions: 1, received: 300, sent: 0, firstSeen: 1000, lastSeen: 1000, yesterdayBalance: 0 }),
  [`/addresses/${address}/history`]: JSON.stringify({ transactions: [{ transaction_id: hash, time: 1000, received: 300, sent: 0, confirmations: 3, is_coinbase: true }], next: '' }),
  [`/addresses/${address}/balance-history`]: JSON.stringify([{ date: '1970-01-01', balance: 300 }]),
  '/info/stats': JSON.stringify([{ time: 0, blocks: 7, redBlocks: 1, transactions: 1, fees: 5, hashrate: 1000, supply: 600 }]),
};

let site: URL;
let explorerOnly: URL;
let publicDir: string;
const startDir = process.cwd();
const now = Date.now;

beforeAll(async () => {
  publicDir = fs.mkdtempSync(path.join(os.tmpdir(), 'qdagexplorer-site-'));
  process.chdir(publicDir); // The core reads its nonce from the current directory.
  fs.writeFileSync('.nonce', 'test');
  fs.writeFileSync('styles.css', 'p{}');
  Date.now = () => 5000;
  const backend = await listen((req, res) => {
    const url = new URL(req.url!, 'http://backend');
    const known = answers[decodeURIComponent(url.pathname)];
    if (url.pathname === '/live') {
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      res.write('event: block\n\n'); // and never ends
    } else if (url.pathname === '/search') {
      const found = { [hash]: { type: 'block', id: hash }, pool: { type: 'address', id: address } }[url.searchParams.get('q')!];
      res.end(JSON.stringify(found ?? { type: '', id: '' }));
    } else if (url.pathname === '/echo') {
      let body = '';
      req.on('data', (chunk) => { body += chunk; }).on('end', () => res.writeHead(418).end(`${req.method} ${req.url} ${body}`));
    } else if (known) {
      res.setHeader('content-type', 'application/json').end(known);
    } else {
      res.writeHead(404).end('{"detail":"There is no such thing"}');
    }
  });
  const packager = await listen((req, res) => {
    if (req.url === '/download') {
      res.writeHead(200, { 'content-type': 'application/zip', 'content-length': 100, 'content-disposition': 'attachment' });
      res.write('half', () => res.destroy());
      return;
    }
    let body = '';
    req.on('data', (chunk) => { body += chunk; }).on('end', () => res.writeHead(418, { 'x-packager': 'yes' }).end(`${req.method} ${req.url} ${body}`));
  });
  site = await listen(createHandler(publicDir, backend, packager));
  explorerOnly = await listen(createHandler(publicDir, backend));
});

afterAll(async () => {
  Date.now = now;
  for (const server of servers) {
    server.closeAllConnections();
    await new Promise((resolve) => { server.close(resolve); });
  }
  process.chdir(startDir);
  fs.rmSync(publicDir, { recursive: true });
});

it.each([
  ['/', 200, 'Moonshot, block by block'], ['/blocks', 200, 'Many blocks are mined at the same time'], [`/blocks/${hash}`, 200, '1.5'],
  [`/blocks/${hash}?page=2`, 404, 'no such page'], ['/transactions', 200, '0.00000005'], ['/transactions', 200, 'mining reward'], ['/transactions', 200, 'Pause'], ['/blocks', 200, 'Pause'], ['/transactions?rewards=no', 200, 'aria-current="true"'], [`/transactions/${hash}`, 200, 'Accepted, 3 confirmations'],
  ['/addresses', 200, 'Pool'], [`/addresses/${address}`, 200, 'mining reward'], ['/stats?days=14', 200, 'Transactions in an hour'],
  ['/stats?days=90', 200, 'Transactions in a day'], ['/search?q=zz', 200, 'Nothing found'], ['/no', 404, 'There is no page at this address.'],
  ['/blocks/xyz', 404, 'There is no such thing'],
  ['/create', 200, 'Start your own network'], ['/create/coins', 200, 'How are coins created?'], ['/create/no', 404, 'There is no page at this address.'],
  ['/fork', 200, 'Opening the fork'], ['/', 200, 'Create a fork'],
])('renders %s', async (url, status, text) => {
  const response = await fetch(new URL(url, site));
  expect(response.status).toBe(status);
  const html = await response.text();
  expect(html.replaceAll('<!-- -->', '')).toContain(text);
  expect(html).not.toMatch(/NaN|undefined|\[object/);
  expect(html).toMatch(/<title[^>]*>[^<]+<\/title>/);
  expect(html).not.toContain('<script>alert');
  expect(html).not.toContain('href="evil.js"');
  expect(html).not.toContain('href="javascript:');
  expect(response.headers.get('content-security-policy')).toContain("script-src 'self';");

  // What the browser starts from is what the server rendered from
  const page = JSON.parse(html.match(/<script id="page-data"[^>]*>(.*?)<\/script>/s)![1]);
  expect(page.url).toBe(url);
  expect(page.canFork).toBe(true);
  expect(page.overview.supply).toBe('1710000000000000001');
});

it('leaves nothing in the page\'s data that a browser or the core would act on', () => {
  const page = { url: '/', time: 1, overview: null, data: note, canFork: true };
  expect(embed(page)).not.toMatch(/[<>='&]/);
  expect(JSON.parse(embed(page))).toEqual(page);
});

it.each([[hash, `/blocks/${hash}`], [' pool ', `/addresses/${address}`]])('goes to what the search for %s finds', async (text, location) => {
  const response = await fetch(new URL(`/search?q=${encodeURIComponent(text)}`, site), { redirect: 'manual' });
  expect(response.status).toBe(302);
  expect(response.headers.get('location')).toBe(location);
});

it('forwards the API, also what never ends', async () => {
  const echo = await fetch(new URL('/api/echo?a=moon:q', site), { method: 'POST', body: 'Möon' });
  expect(echo.status).toBe(418);
  expect(await echo.text()).toBe('POST /echo?a=moon:q Möon');

  const stop = new AbortController();
  const live = await fetch(new URL('/api/live', site), { signal: stop.signal });
  const { value } = await live.body!.getReader().read();
  expect(new TextDecoder().decode(value)).toBe('event: block\n\n');
  stop.abort();
});

it('forwards what concerns forks to the packager, unchanged', async () => {
  const response = await fetch(new URL('/api/fork', site), { method: 'POST', body: '{"name": "Möon"}' });
  expect(response.status).toBe(418);
  expect(response.headers.get('x-packager')).toBe('yes');
  expect(await response.text()).toBe('POST /api/fork {"name": "Möon"}');
  await expect(fetch(new URL('/download', site), { method: 'POST', body: 'a=b' }).then((package_) => package_.text())).rejects.toThrow();
});

it('lets no browser keep an old stylesheet', async () => {
  const response = await fetch(new URL('/public/styles.css', site));
  expect(await response.text()).toBe('p{}');
  expect(response.headers.get('cache-control')).toBe('no-cache');
});

it('is only an explorer without a packager', async () => {
  expect(await (await fetch(new URL('/', explorerOnly))).text()).not.toContain('Create a fork');
  expect((await fetch(new URL('/create', explorerOnly))).status).toBe(404);
  expect((await fetch(new URL('/api/fork', explorerOnly))).headers.get('x-packager')).toBeNull();
});

it('makes forks while the explorer is not running, and says so when the packager is not', async () => {
  const nowhere = new URL('http://127.0.0.1:1');
  const lonely = await listen(createHandler(publicDir, nowhere, nowhere));
  const page = await fetch(new URL('/create', lonely));
  expect(page.status).toBe(200);
  expect(await page.text()).toContain('Start your own network');
  const log = jest.spyOn(console, 'error').mockImplementation(() => undefined);
  const response = await fetch(new URL('/api/platforms', lonely));
  log.mockRestore();
  expect(response.status).toBe(502);
  expect(await response.text()).toContain('not running');
});

it('says so when the explorer is not running', async () => {
  const lonely = await listen(createHandler(publicDir, new URL('http://127.0.0.1:1')));
  const page = await fetch(new URL('/', lonely));
  expect(page.status).toBe(502);
  expect(await page.text()).toContain('does not answer right now');
  const log = jest.spyOn(console, 'error').mockImplementation(() => undefined);
  const api = await fetch(new URL('/api/blocks', lonely));
  log.mockRestore();
  expect(api.status).toBe(502);
  expect(await api.json()).toHaveProperty('detail');
});

it('says so while the index is being made', async () => {
  const preparing = await listen((req, res) => {
    const isOverview = req.url === '/info/overview';
    res.writeHead(isOverview ? 200 : 503).end(isOverview ? answers['/info/overview'].replace('"isReady":true', '"isReady":false') : '{"detail":"no"}');
  });
  const page = await fetch(new URL('/', await listen(createHandler(publicDir, preparing))));
  expect(await page.text()).toContain('Not ready yet');
});

it('takes no bodies on pages, which the core would store', async () => {
  const status = (method: string) => new Promise((resolve) => {
    http.request(site, { method, headers: { 'content-length': 3 } }, (response) => resolve(response.resume().statusCode)).end('abc');
  });
  expect(await status('POST')).toBe(405);
  expect(await status('GET')).toBe(400);
});
