import http, { IncomingMessage, RequestListener, ServerResponse } from "node:http";
import { pipeline } from "node:stream";
import { StaticRouter } from "react-router";
import { ApiError, getFrom } from "../client/api";
import App from "../client/App";
import { loadPage, Shown } from "../client/pages";
import { assets } from "./core/assets";
import { renderer } from "./core/renderer";
import { createRouter, handleRequest } from "./core/server";

const headers = {
  "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
    "form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
  "X-Content-Type-Options": "nosniff",
  "Referrer-Policy": "no-referrer",
};

function refuse(res: ServerResponse, status: number, message: string) {
  res.writeHead(status, { ...headers, "Content-Type": "text/plain; charset=utf-8", "Connection": "close" }).end(message);
}

const passedOn = ['content-type', 'content-length', 'transfer-encoding', 'accept-encoding'];

/** What the pages about forks ask the packager, by the paths it has them under. */
const packagerPaths = ['/api/platforms', '/api/fork', '/api/open', '/download'];

/** Forwards a request to one of the programs behind the site, and what it answers as it comes. notRunning answers when it does not. */
function forward(backend: URL, path: string, agent: http.Agent, req: IncomingMessage, res: ServerResponse, notRunning: () => void) {
  const passed = Object.fromEntries(passedOn.flatMap((name) => (req.headers[name] ? [[name, req.headers[name]]] : [])));
  const url = { hostname: backend.hostname, port: backend.port, path };
  const request = http.request({ ...url, agent, method: req.method, headers: passed }, (response) => {
    const { connection: _, 'keep-alive': __, ...answered } = response.headers;
    res.writeHead(response.statusCode!, answered);
    // What breaks off has to break off for the visitor too, or half a package would look complete.
    pipeline(response, res, () => undefined);
  });
  request.on('error', (error) => {
    if (res.headersSent || res.destroyed) {
      res.destroy();
      return;
    }
    console.error(`The program at ${backend.origin} does not answer: ${error.message}`);
    notRunning();
  });
  res.on('close', () => request.destroy());
  req.pipe(request);
}

/** JSON for a script element. The core looks for links in the page's text, so what looks like one is written differently. */
export const embed = (page: Shown) => JSON.stringify(page).replace(/[<>&='\u2028\u2029]/g,
  (character) => `\\u${character.charCodeAt(0).toString(16).padStart(4, '0')}`);

const isAnyHash = /^[0-9a-fA-F]{64}$/;

/**
 * Answers every request: those for the backend and the packager are forwarded, the others are pages and files. Without
 * a packager the site is only an explorer.
 */
export function createHandler(publicDir: string, backend: URL, packager?: URL): RequestListener {
  const get = getFrom(backend.origin);
  const agent = new http.Agent({ keepAlive: true, maxFreeSockets: 32 });
  // The core removes characters from the address that the network's addresses have, such as the colon.
  const urls = new WeakMap<object, string>();
  const router = createRouter();
  router.Middleware(assets(publicDir));
  router.Get("*", async (req, res) => {
    try {
      const url = urls.get(req)!;
      const { pathname, searchParams } = new URL(url, 'http://site');
      const text = searchParams.get('q')?.trim();
      if (pathname === '/search' && text) {
        const found = await get<{ type: string; id: string }>(`/search?q=${encodeURIComponent(text)}`)
          .catch((error) => { if (error instanceof ApiError) return undefined; throw error; });
        const list = found && { block: 'blocks', transaction: 'transactions', address: 'addresses' }[found.type];
        if (list && (isAnyHash.test(found.id) || list === 'addresses')) {
          res.writeHead(302, { ...headers, Location: `/${list}/${encodeURIComponent(found.id).replace('%3A', ':')}`, "Cache-Control": "no-store" }).end();
          return;
        }
      }

      const page = await loadPage(get, url, packager !== undefined);
      res.setHeader("Content-Security-Policy", headers["Content-Security-Policy"]);
      res.setHeader("Cache-Control", "no-store");
      if (page.problem) res.status(page.problem.status);
      await renderer({
        res,
        publicDir,
        // The core adds up what is missing here to NaN, which ends the head early.
        headTags: { title: '', meta: '', link: '', script: '', base: '', style: '' },
        jsx: (
          <html lang="en">
            <head>
              <meta charSet="utf-8" />
              <meta name="viewport" content="width=device-width, initial-scale=1" />
              <link rel="icon" href="/icon.svg" type="image/svg+xml" />
            </head>
            <body>
              <div id="root">
                <StaticRouter location={url}>
                  <App first={page} />
                </StaticRouter>
              </div>
              <script id="page-data" type="application/json" dangerouslySetInnerHTML={{ __html: embed(page) }} />
            </body>
          </html>
        ),
      });
    } catch (error) {
      console.error(error);
      if (res.headersSent) res.destroy();
      else refuse(res, 500, 'The page could not be made.');
    }
  });

  return (req, res) => {
    const path = req.url!.split('?')[0];
    if (packager && packagerPaths.includes(path)) {
      forward(packager, req.url!, agent, req, res, () => refuse(res, 502, 'The part of this site that makes packages is not running. Try again later.'));
      return;
    }
    if (path.startsWith('/api/')) {
      forward(backend, req.url!.slice('/api'.length), agent, req, res, () => {
        res.writeHead(502, { ...headers, "Content-Type": "application/json", "Connection": "close" })
          .end('{"detail":"The explorer does not answer right now. Try again in a moment."}');
      });
      return;
    }
    // The core parses every body, and stores the files in it, before it looks for a route. No page takes one.
    if (req.method !== 'GET' && req.method !== 'HEAD') {
      refuse(res, 405, 'Method not allowed.');
      return;
    }
    if (req.headers['transfer-encoding'] !== undefined || Number(req.headers['content-length'] ?? 0) !== 0) {
      refuse(res, 400, 'Pages take no request body.');
      return;
    }
    if (!path.startsWith('/') || path.startsWith('//')) {
      refuse(res, 400, 'Bad address.');
      return;
    }
    if (path.endsWith('/styles.css')) {
      // The core lets browsers keep it for hours. Unlike the scripts its name stays the same, so a new page would get the old one.
      const setHeader = res.setHeader.bind(res);
      res.setHeader = (name, value) => setHeader(name, name === 'Cache-Control' ? 'no-cache' : value);
    }
    urls.set(req, req.url!);
    for (const [name, value] of Object.entries(headers)) res.setHeader(name, value);
    handleRequest(router, req, res);
  };
}
