/** The answers of the form, and the calls to the backend. No React here, so that all of it can be tested alone. */

export type StepName = 'name' | 'coins' | 'network' | 'check';

/** The fields of each step, by the names the backend uses in its problems. */
export const steps: { name: StepName; label: string; fields: Field[] }[] = [
  { name: 'name', label: 'Name', fields: ["name", "ticker", "addressPrefix", "id", "website", "genesisMessage"] },
  { name: 'coins', label: 'Coins', fields: ["blockReward", "yearlyReductionPermille", "launchBlocks", "launchBlockReward"] },
  { name: 'network', label: 'Network', fields: ["genesisTimestamp", "seedNodes", "p2pPort", "rpcPort", "dnsSeeds"] },
  { name: 'check', label: 'Check', fields: [] },
];

export type Field =
  | 'name' | 'ticker' | 'addressPrefix' | 'id' | 'website' | 'genesisMessage'
  | 'blockReward' | 'yearlyReductionPermille' | 'launchBlocks' | 'launchBlockReward'
  | 'genesisTimestamp' | 'seedNodes' | 'p2pPort' | 'rpcPort' | 'dnsSeeds';

/** What the form shows. Every field is the text in its input. */
export type Form = Record<Field, string> & { when: 'now' | 'later' };

/** What the visitor entered. The other fields have suggestions, which follow the name. */
export type Answers = Partial<Form>;

export interface Problem { field: string; message: string }

/** The backend's description of a fork. Without problems, every field is there. */
export interface Fork {
  problems: Problem[];
  /** The network file. It must stay as it is: its amounts can be larger than JavaScript's numbers hold. */
  definition: string;
  name: string;
  ticker: string;
  networkName: string;
  startTime: number;
  launchCoins: string;
  supply: { years: number; coins: string }[];
  finalSupply: string;
  endless: boolean;
}

export interface Platform { id: string; label: string }

const defaults: Form = {
  name: '', ticker: '', addressPrefix: '', id: '', website: '', genesisMessage: '',
  blockReward: '5', yearlyReductionPermille: '20', launchBlocks: '0', launchBlockReward: '0',
  genesisTimestamp: '', seedNodes: '', p2pPort: '', rpcPort: '', dnsSeeds: '', when: 'now',
};

/** Fills the fields that the visitor left alone. */
export function complete(answers: Answers): Form {
  const alphanumeric = (answers.name ?? '').normalize('NFD').toLowerCase().replace(/[^a-z0-9]/g, '').replace(/^[0-9]+/, '');
  const letters = alphanumeric.replace(/[0-9]/g, '');
  const id = answers.id ?? alphanumeric.slice(0, 20);
  // Ports that differ between forks, so that two can run on one computer. Below 32768 no system uses them for
  // outgoing connections.
  let hash = 0;
  for (const character of id) hash = (hash * 31 + character.charCodeAt(0)) % 6000;
  return {
    ...defaults,
    id,
    ticker: letters.slice(0, 4).toUpperCase(),
    addressPrefix: letters.slice(0, 20),
    rpcPort: String(20000 + hash * 2),
    p2pPort: String(20001 + hash * 2),
    ...answers,
  };
}

export const list = (text: string): string[] => text.split(/[\s,]+/).filter(Boolean);

/** The backend's request. Amounts stay texts, because JavaScript's numbers do not hold every amount. */
export function toRequest(form: Form) {
  const decimal = (text: string) => text.replace(',', '.');
  return {
    name: form.name,
    id: form.id,
    ticker: form.ticker,
    addressPrefix: form.addressPrefix,
    website: form.website,
    genesisMessage: form.genesisMessage,
    blockReward: decimal(form.blockReward),
    yearlyReductionPercent: decimal(form.yearlyReductionPermille),
    launchBlocks: form.launchBlocks,
    launchBlockReward: decimal(form.launchBlockReward),
    p2pPort: form.p2pPort,
    rpcPort: form.rpcPort,
    seedNodes: list(form.seedNodes),
    dnsSeeds: list(form.dnsSeeds),
    // 0 means now. A missing time is sent as one that is long past, for the backend to refuse.
    startTime: form.when === 'later' ? new Date(form.genesisTimestamp).getTime() || 1 : 0,
  };
}

/** The pages about forks. Those of the explorer are in pages.ts. */
const forkPages = ['/create', ...steps.map(({ name }) => `/create/${name}`), '/fork'];
export const isForkPage = (pathname: string): boolean => forkPages.includes(pathname.replace(/(?<=.)\/$/, ''));

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(path, init);
  } catch {
    throw new Error('No answer from the server. Check your connection and try again.');
  }
  if (!response.ok) {
    // What concerns forks is refused in plain text, but the site and the API do it in JSON
    const isJSON = response.headers.get('content-type')?.startsWith('application/json');
    throw new Error(isJSON ? (await response.json()).detail : await response.text());
  }
  return response.json();
}

export const checkFork = (form: Form) => call<Fork>('/api/forks/create', { method: 'POST', body: JSON.stringify(toRequest(form)) });
export const openFork = (definition: string) => call<Fork>('/api/forks/open', { method: 'POST', body: definition });
export const loadPlatforms = () => call<Platform[]>('/api/forks/platforms');

/** The index of the first step up to last with a problem, or -1. */
export const firstStepWithProblem = (problems: Problem[], last: number): number =>
  steps.findIndex(({ fields }, index) => index <= last && problems.some(({ field }) => fields.includes(field as Field)));

/**
 * A fork's address holds its whole network file, after the #, which browsers do not send to the server. Everyone who
 * opens it gets packages for the same network, and nothing has to be stored.
 */
export function forkPath(definition: string): string {
  const bytes = new TextEncoder().encode(definition);
  const encoded = btoa(Array.from(bytes, (byte) => String.fromCharCode(byte)).join(''));
  return `/fork#${encoded.replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')}`;
}

/** The network file in a fork's address, or null if there is none. */
export function definitionFrom(hash: string): string | null {
  try {
    const binary = atob(hash.replace(/^#/, '').replace(/-/g, '+').replace(/_/g, '/'));
    return new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(binary, (character) => character.charCodeAt(0))) || null;
  } catch {
    return null;
  }
}

export const finalSupply = (fork: Fork): string => (fork.endless ? 'No limit' : `${fork.finalSupply} ${fork.ticker}`);
export const localTime = (time: number): string =>
  new Date(time).toLocaleString(undefined, { dateStyle: 'long', timeStyle: 'short' });
