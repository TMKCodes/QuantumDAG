import http, { IncomingMessage, RequestListener, ServerResponse } from "node:http";
import { pipeline } from "node:stream";
import { StaticRouter } from "react-router";
import App from "../client/App";
import { steps } from "../client/fork";
import { assets } from "./core/assets";
import { renderer } from "./core/renderer";
import { createRouter, handleRequest } from "./core/server";

const pages = ['/', '/fork', ...steps.map(({ name }) => `/create/${name}`)];

const headers = {
  "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
    "form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
  "X-Content-Type-Options": "nosniff",
  "Referrer-Policy": "no-referrer",
};

function refuse(res: ServerResponse, status: number, message: string) {
  res.writeHead(status, { ...headers, "Content-Type": "text/plain; charset=utf-8", "Connection": "close" }).end(message);
}

/** Forwards a request to the packager, without holding the request or the package in memory. */
function forward(packager: URL, req: IncomingMessage, res: ServerResponse) {
  const passed = Object.fromEntries(
    ['content-type', 'content-length', 'transfer-encoding'].flatMap((name) => (req.headers[name] ? [[name, req.headers[name]]] : [])));
  const request = http.request(new URL(req.url!, packager), { method: req.method, headers: passed }, (response) => {
    const { connection: _, 'keep-alive': __, ...answered } = response.headers;
    res.writeHead(response.statusCode!, answered);
    // A package that breaks off has to break off for the visitor too, or half of it would look complete.
    pipeline(response, res, () => undefined);
  });
  request.on('error', (error) => {
    if (res.headersSent) {
      res.destroy();
      return;
    }
    console.error(`The packager at ${packager.origin} does not answer: ${error.message}`);
    refuse(res, 502, 'The part of this site that makes packages is not running. Try again later.');
  });
  res.on('close', () => request.destroy());
  req.pipe(request);
}

/** Answers every request: the packager's ones are forwarded, the others are pages and files. */
export function createHandler(publicDir: string, packager: URL): RequestListener {
  const router = createRouter();
  router.Middleware(assets(publicDir));
  router.Get("*", (req, res) => {
    const path = req.url!.split('?')[0];
    res.setHeader("Content-Security-Policy", headers["Content-Security-Policy"]);
    res.setHeader("Cache-Control", "no-cache");
    if (!pages.includes(path)) res.status(404);
    renderer({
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
              <StaticRouter location={path}>
                <App />
              </StaticRouter>
            </div>
          </body>
        </html>
      ),
    }).catch((error) => {
      console.error(error);
      if (res.headersSent) res.destroy();
      else refuse(res, 500, 'The page could not be made.');
    });
  });

  return (req, res) => {
    const path = req.url!.split('?')[0];
    if (path === '/download' || path.startsWith('/api/')) {
      forward(packager, req, res);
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
    for (const [name, value] of Object.entries(headers)) res.setHeader(name, value);
    handleRequest(router, req, res);
  };
}
