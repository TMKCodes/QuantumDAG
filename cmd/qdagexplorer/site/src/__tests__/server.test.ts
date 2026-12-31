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
  inputs: [{ index: 0, previous_outpoint_hash: hash, previous_outpoint_index: 1, previous_outpoint_address: address, previous_outpoint_amount: 150_000_005, signature_type: 'ML-DSA-65', multisig: '2 of 3' }],
  outputs: [{ index: 0, amount: 150_000_000, script_public_key: '20', script_public_key_address: address }],
};
const analysis = {
  scripts: [
    { role: 'signature', version: 0, hex: '5253', instructions: [{ offset: 0, opcode: 'OP_2', meaning: 'Puts the number 2 on the stack' }, { offset: 1, opcode: 'OP_3', meaning: note }] },
    { role: 'output', version: 0, type: 'nonstandard', hex: '9387', instructions: [{ offset: 0, opcode: 'OP_ADD', meaning: 'Adds' }, { offset: 1, opcode: 'OP_EQUAL', meaning: 'Compares' }] },
  ],
  steps: [{ script: 0, instruction: 0, kept: 0, pushed: ['02'], altKept: 0, altPushed: [] }, { script: 0, instruction: 1, kept: 1, pushed: ['03'], altKept: 0, altPushed: [] },
    { script: 1, instruction: 0, kept: 0, pushed: ['05'], altKept: 0, altPushed: [] }],
  isShortened: false, result: { status: 'invalid', code: 'ErrInvalidStackOperation', message: note },
};
const answers: Record<string, string> = {
  '/scripts/analyze': JSON.stringify(analysis),
  [`/transactions/${hash}/inputs/0/script`]: JSON.stringify({ ...analysis, input: { transactionId: hash, index: 0, sequence: '18446744073709551615', lockTime: '0', sigOpCount: 1, countedSigOps: 0,
    isAccepted: true, coin: { index: 1, transaction_id: hash, amount: 150_000_005, script_public_key: '9387', script_public_key_address: '' } } }),
  '/info/overview': `{"network":{"name":"moonshot-1","title":"Moonshot","ticker":"MOON","website":"javascript:alert(1)","addressPrefix":"moon","blocksPerSecond":10,"maxSupply":1710000000000000001,"maxBlockMass":700000,"coinbaseMaturity":200,"inputMinAge":1000,
    "finalityDepth":36000,"pruningDepth":97682,"difficultyWindow":5280,"maxBlockParents":16,"p2pPort":"44413","rpcPort":"44412","genesisHash":"ab"},
    "blueScore":7,"daaScore":7,"time":1000,"hashrate":1000,"supply":1710000000000000001,"blockReward":500000000,"blocks":7,"transactions":1,"addresses":1,"mempoolSize":0,
    "nextReduction":null,"price":null,"index":{"isReady":true,"isAtTip":true,"problem":"","historyStart":86400000},"makesForks":true}`,
  '/info/emission': '[{"year":1,"blockReward":1000000000,"supply":325578400000000000},{"year":2,"blockReward":816496580,"supply":583246000000000000}]',
  '/blocks/latest': JSON.stringify([summary]),
  '/transactions/latest': JSON.stringify({ transactions: [{ transaction_id: hash, time: 1000, amount: 150_000_000, fee: 5, inputs: 1, outputs: 1, confirmations: 3, is_coinbase: false, signature_types: ['ML-DSA-87'] },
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
    } else if (url.pathname === '/scripts/analyze') {
      let body = '';
      req.on('data', (chunk) => { body += chunk; }).on('end', () => {
        const isHex = /^[0-9a-f]*$/.test(JSON.parse(body).scriptPublicKey);
        const isAlone = JSON.parse(body).signatureScript === '';
        res.writeHead(isHex ? 200 : 400).end(isHex ? (isAlone ? JSON.stringify({ ...analysis, steps: [], result: { status: 'output', message: note } }) : known) : '{"detail":"scriptPublicKey has to be hex digits"}');
      });
    } else if (url.pathname === '/echo') {
      let body = '';
      req.on('data', (chunk) => { body += chunk; }).on('end', () => res.writeHead(418).end(`${req.method} ${req.url} ${body}`));
    } else if (url.pathname === '/forks/download') {
      res.writeHead(200, { 'content-type': 'application/zip', 'content-length': 100, 'content-disposition': 'attachment' });
      res.write('half', () => res.destroy());
    } else if (known) {
      res.setHeader('content-type', 'application/json').end(known);
    } else {
      res.writeHead(404).end('{"detail":"There is no such thing"}');
    }
  });
  site = await listen(createHandler(publicDir, backend));
  explorerOnly = await listen(createHandler(publicDir, await listen((req, res) => {
    const isOverview = req.url === '/info/overview';
    res.writeHead(isOverview ? 200 : 404).end(isOverview ? answers['/info/overview'].replace('"makesForks":true', '"makesForks":false') : '{"detail":"no"}');
  })));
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
  [`/transactions/${hash}`, 200, `/transactions/${hash}/inputs/0`], [`/transactions/${hash}/inputs/0`, 200, '1 declared, 0 counted'], [`/transactions/${hash}/inputs/0`, 200, 'OP_ADD'],
  [`/transactions/${hash}/inputs/7`, 404, 'There is no such thing'], ['/scripts', 200, 'Two ways to spend'], ['/scripts?output=9387&signature=5253', 200, 'Step 3 of 3'], ['/scripts?output=9387', 200, 'This is an output script.'], ['/scripts?output=', 200, 'Paste one'],
  ['/create', 200, 'Start your own network'], ['/create/coins', 200, 'How are coins created?'], ['/create/no', 404, 'There is no page at this address.'],
  [`/transactions/${hash}`, 200, 'ML-DSA-65 multisig, 2 of 3'], ['/transactions', 200, 'ML-DSA-87'],
  ['/wiki', 200, 'Mass and fees'], ['/wiki/blocks', 200, '10 blocks a second'], ['/wiki/transactions', 200, 'after 1,200 more blocks'], ['/wiki/addresses', 200, 'moon:qs'],
  ['/wiki/signatures', 200, '2,592'], ['/wiki/mass', 200, '8,817 g'], ['/wiki/scripts', 200, 'script analyzer'], ['/wiki/network', 200, '36,000 blocks, about 1 hour'], ['/wiki/mining', 200, 'about 8.8 minutes'], ['/wiki/supply', 200, '5,832,460,000 MOON'],
  ['/wiki/finality', 200, 'about 2.7 hours'], ['/wiki/quantum', 200, 'Shor’s algorithm'], ['/wiki/node', 200, 'open TCP port 44413'], ['/wiki/forks', 200, 'create a fork'], ['/wiki/no', 404, 'The wiki has no such article.'],
  ['/privacy', 200, 'Command line wallet'], ['/privacy/mobile-wallet', 200, 'never leave your device'], ['/privacy/cli-wallet', 200, 'The keys file'],
  ['/privacy/explorer', 200, 'It sets no cookies'], ['/privacy/explorer', 200, 'after one year at the latest'], ['/privacy/network/', 200, 'If you run a node'], ['/privacy/no', 404, 'There is no page at this address.'],
  ['/terms', 200, 'The law of Finland applies'], ['/risks', 200, 'A transaction is final.'], ['/security/', 200, 'Report a vulnerability'], ['/terms/no', 404, 'There is no page at this address.'],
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
  expect(page.overview.supply).toBe('1710000000000000001');
});

it('shows a mistake in a script next to it', async () => {
  const response = await fetch(new URL('/scripts?output=0x%2093%0A87', site));
  expect(await response.text()).toContain('OP_EQUAL');
  const wrong = await fetch(new URL('/scripts?output=xyz', site));
  expect(wrong.status).toBe(200);
  const html = await wrong.text();
  expect(html).toContain('has to be hex digits');
  expect(html).toContain('>xyz</textarea>');
});

it('leaves nothing in the page\'s data that a browser or the core would act on', () => {
  const page = { url: '/', time: 1, overview: null, data: note };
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

it('breaks a package off when the backend does, so that half of one does not look complete', async () => {
  await expect(fetch(new URL('/api/forks/download', site), { method: 'POST', body: 'a=b' }).then((package_) => package_.text())).rejects.toThrow();
});

it('lets no browser keep an old stylesheet', async () => {
  const response = await fetch(new URL('/public/styles.css', site));
  expect(await response.text()).toBe('p{}');
  expect(response.headers.get('cache-control')).toBe('no-cache');
});

it('is only an explorer when the backend makes no forks', async () => {
  expect(await (await fetch(new URL('/', explorerOnly))).text()).not.toContain('Create a fork');
  expect((await fetch(new URL('/create', explorerOnly))).status).toBe(404);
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

it('shows the policies without a backend, but not on the site of a fork', async () => {
  const overviewIs = async (status: number, body: string) => listen(createHandler(publicDir, await listen((_, res) => { res.writeHead(status).end(body); })));
  const down = await overviewIs(503, '{"detail":"no"}');
  const preparing = await overviewIs(200, answers['/info/overview'].replace('"isReady":true', '"isReady":false'));
  for (const base of [down, preparing]) {
    const response = await fetch(new URL('/privacy/mobile-wallet', base));
    expect(response.status).toBe(200);
    expect(await response.text()).toContain('never leave your device');
    for (const path of ['/terms', '/risks', '/security']) expect((await fetch(new URL(path, base))).status).toBe(200);
  }
  expect((await fetch(new URL('/blocks', down))).status).toBe(503);

  const fork = await overviewIs(200, answers['/info/overview'].replace('"network":{', '"network":{"isFork":true,'));
  const response = await fetch(new URL('/privacy/mobile-wallet', fork));
  expect(response.status).toBe(404);
  expect(await response.text()).not.toContain('href="/privacy"');
  for (const path of ['/terms', '/risks', '/security']) {
    const refused = await fetch(new URL(path, fork));
    expect(refused.status).toBe(404);
    expect(await refused.text()).not.toContain(`href="${path}"`);
  }
});
