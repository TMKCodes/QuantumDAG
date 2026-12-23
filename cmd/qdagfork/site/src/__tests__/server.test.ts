import { jest } from "@jest/globals";
import fs from "node:fs";
import http, { RequestListener, Server } from "node:http";
import { AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { createHandler } from "../server/handler";

const servers: Server[] = [];
const listen = async (listener: RequestListener): Promise<URL> => {
  const server = http.createServer(listener);
  servers.push(server);
  await new Promise<void>((resolve) => { server.listen(0, '127.0.0.1', resolve); });
  return new URL(`http://127.0.0.1:${(server.address() as AddressInfo).port}`);
};

let site: URL;
let publicDir: string;
const startDir = process.cwd();

beforeAll(async () => {
  publicDir = fs.mkdtempSync(path.join(os.tmpdir(), 'qdagfork-site-'));
  process.chdir(publicDir); // The core reads its nonce from the current directory.
  fs.writeFileSync('.nonce', 'test');
  fs.writeFileSync('styles.css', 'p{}');
  const packager = await listen((req, res) => {
    if (req.url === '/download') {
      res.writeHead(200, { 'content-type': 'application/zip', 'content-length': 100, 'content-disposition': 'attachment' });
      res.write('half', () => res.destroy());
      return;
    }
    let body = '';
    req.on('data', (chunk) => { body += chunk; }).on('end', () => res.writeHead(418, { 'x-packager': 'yes' }).end(`${req.method} ${req.url} ${body}`));
  });
  site = await listen(createHandler(publicDir, packager));
});

afterAll(async () => {
  for (const server of servers) {
    server.closeAllConnections();
    await new Promise((resolve) => { server.close(resolve); });
  }
  process.chdir(startDir);
  fs.rmSync(publicDir, { recursive: true });
});

it('forwards the packager\'s requests and answers unchanged', async () => {
  const response = await fetch(new URL('/api/fork', site), { method: 'POST', body: '{"name": "Möon"}' });
  expect(response.status).toBe(418);
  expect(response.headers.get('x-packager')).toBe('yes');
  expect(await response.text()).toBe('POST /api/fork {"name": "Möon"}');
});

it('breaks off a package that the packager broke off', async () => {
  await expect(fetch(new URL('/download', site), { method: 'POST', body: 'a=b' }).then((response) => response.text())).rejects.toThrow();
});

it('says so when the packager is not running', async () => {
  const lonely = await listen(createHandler(publicDir, new URL('http://127.0.0.1:1')));
  const log = jest.spyOn(console, 'error').mockImplementation(() => undefined);
  const response = await fetch(new URL('/api/platforms', lonely));
  log.mockRestore();
  expect(response.status).toBe(502);
  expect(await response.text()).toContain('not running');
});

it.each([['/', 200, 'Start your own network'], ['/create/coins', 200, 'How are coins created?'], ['/create/no', 404, 'There is no page here'],
  ['/fork', 200, 'Opening the fork'], ['/no', 404, 'There is no page here']])('renders %s', async (url, status, text) => {
  const response = await fetch(new URL(url, site));
  expect(response.status).toBe(status);
  const html = await response.text();
  expect(html).toContain(text);
  expect(html).not.toMatch(/NaN|undefined/);
  expect(html).toMatch(/<title[^>]*>[^<]+<\/title>/);
  expect(response.headers.get('content-security-policy')).toContain("script-src 'self';");
});

it('takes no bodies on pages, which the core would store', async () => {
  const status = (method: string) => new Promise((resolve) => {
    http.request(site, { method, headers: { 'content-length': 3 } }, (response) => resolve(response.resume().statusCode)).end('abc');
  });
  expect(await status('POST')).toBe(405);
  expect(await status('GET')).toBe(400);
});
