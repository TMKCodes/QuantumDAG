import { ComponentType } from "react";
import { matchPath } from "react-router";
import { ApiError, Get, Overview } from "./api";
import { isForkPage } from "./fork/fork";
import { Address, loadAddress } from "./routes/Address";
import { Addresses, loadAddresses } from "./routes/Addresses";
import { Block, loadBlock } from "./routes/Block";
import { Blocks, loadBlocks } from "./routes/Blocks";
import { Home, loadHome } from "./routes/Home";
import { InputScript, loadInputScript } from "./routes/InputScript";
import { isPolicyPage } from "./routes/Policies";
import { isPrivacyPage } from "./routes/Privacy";
import { loadScripts, Scripts } from "./routes/Scripts";
import { loadSearch, Search } from "./routes/Search";
import { loadStats, Stats } from "./routes/Stats";
import { loadTransaction, Transaction } from "./routes/Transaction";
import { loadTransactions, Transactions } from "./routes/Transactions";
import { loadWiki, Wiki } from "./routes/Wiki";

interface Page {
  path: string;
  load: (get: Get, params: Record<string, string>, query: URLSearchParams) => Promise<unknown>;
  View: ComponentType<{ data: any; query: URLSearchParams }>;
}
const pages: Page[] = [
  { path: '/', load: loadHome, View: Home },
  { path: '/blocks', load: loadBlocks, View: Blocks },
  { path: '/blocks/:hash', load: loadBlock, View: Block },
  { path: '/transactions', load: loadTransactions, View: Transactions },
  { path: '/transactions/:id', load: loadTransaction, View: Transaction },
  { path: '/transactions/:id/inputs/:index', load: loadInputScript, View: InputScript },
  { path: '/scripts', load: loadScripts, View: Scripts },
  { path: '/addresses', load: loadAddresses, View: Addresses },
  { path: '/addresses/:address', load: loadAddress, View: Address },
  { path: '/stats', load: loadStats, View: Stats },
  { path: '/wiki', load: loadWiki, View: Wiki },
  { path: '/wiki/:article', load: loadWiki, View: Wiki },
  { path: '/search', load: loadSearch, View: Search },
];

function find(url: string) {
  const { pathname, searchParams } = new URL(url, 'http://site');
  for (const page of pages) {
    const match = matchPath(page.path, pathname);
    if (match) return { page, params: match.params as Record<string, string>, query: searchParams };
  }
  return undefined;
}

export const viewOf = (url: string) => {
  const found = find(url);
  return found && { View: found.page.View, query: found.query };
};

/** A page that is ready to be shown. The server hands it to the browser as JSON. */
export interface Shown {
  url: string;
  time: number;
  overview: Overview | null;
  data?: unknown;
  problem?: { status: number; message: string };
}

export async function loadPage(get: Get, url: string): Promise<Shown> {
  const failed = (error: unknown) => {
    if (!(error instanceof ApiError)) throw error;
    return { status: error.status, message: error.message };
  };
  let problem: Shown['problem'];
  const found = find(url);
  const [overview, data] = await Promise.all([
    get<Overview>('/info/overview').catch((error) => { problem = failed(error); return null; }),
    found?.page.load(get, found.params, found.query).catch((error) => { problem ??= failed(error); return undefined; }),
  ]);
  // The policies are QuantumDAG's, not those of whoever runs a fork
  const { pathname } = new URL(url, 'http://site');
  if ((isPrivacyPage(pathname) || isPolicyPage(pathname)) && !overview?.network.isFork) return { url, time: Date.now(), overview };
  // The pages about forks load nothing here, see ForkPages.tsx
  const isKnown = found || (overview?.makesForks && isForkPage(pathname));
  if (!isKnown) problem ??= { status: 404, message: 'There is no page at this address.' };
  return { url, time: Date.now(), overview, data, problem };
}
