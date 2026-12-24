import { ComponentType } from "react";
import { matchPath } from "react-router";
import { ApiError, Get, Overview } from "./api";
import { isForkPage } from "./fork/fork";
import { Address, loadAddress } from "./routes/Address";
import { Addresses, loadAddresses } from "./routes/Addresses";
import { Block, loadBlock } from "./routes/Block";
import { Blocks, loadBlocks } from "./routes/Blocks";
import { Home, loadHome } from "./routes/Home";
import { loadSearch, Search } from "./routes/Search";
import { loadStats, Stats } from "./routes/Stats";
import { loadTransaction, Transaction } from "./routes/Transaction";
import { loadTransactions, Transactions } from "./routes/Transactions";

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
  { path: '/addresses', load: loadAddresses, View: Addresses },
  { path: '/addresses/:address', load: loadAddress, View: Address },
  { path: '/stats', load: loadStats, View: Stats },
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
  /** Whether this site makes forks too. */
  canFork: boolean;
}

export async function loadPage(get: Get, url: string, canFork: boolean): Promise<Shown> {
  if (canFork && isForkPage(new URL(url, 'http://site').pathname)) {
    // Only the site's header and footer use the overview, and a fork can be made while the explorer is down
    return { url, time: Date.now(), overview: await get<Overview>('/info/overview').catch(() => null), canFork };
  }
  const failed = (error: unknown) => {
    if (!(error instanceof ApiError)) throw error;
    return { status: error.status, message: error.message };
  };
  let problem: Shown['problem'];
  const found = find(url);
  if (!found) problem = { status: 404, message: 'There is no page at this address.' };
  const [overview, data] = await Promise.all([
    get<Overview>('/info/overview').catch((error) => { problem = failed(error); return null; }),
    found?.page.load(get, found.params, found.query).catch((error) => { problem ??= failed(error); return undefined; }),
  ]);
  return { url, time: Date.now(), overview, data, problem, canFork };
}
