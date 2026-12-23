import http from "node:http";
import { writeNonceToFile } from "./core/nonce";
import { createHandler } from "./handler";

const publicDir = process.argv[2] === "development" ? "./build-dev/public" : "./build/public";
const host = process.env.HOST || "127.0.0.1";
const port = Number(process.env.PORT || 8092);
const backend = new URL(process.env.BACKEND || "http://127.0.0.1:8093");

writeNonceToFile();
http.createServer(createHandler(publicDir, backend)).listen(port, host, () => {
  console.log(`Open http://${host}:${port} to see the explorer`);
});
