/** A 64 bit number. Those too long for JavaScript's numbers are kept as text, see parse. */
export type Amount = number | string;

export interface Network {
  name: string; title: string; ticker: string; website: string; addressPrefix: string; genesisHash: string;
  blocksPerSecond: number; maxSupply: Amount; maxBlockMass: number; coinbaseMaturity: number; inputMinAge: number; isFork: boolean;
  finalityDepth: number; pruningDepth: number; difficultyWindow: number; maxBlockParents: number; p2pPort: string; rpcPort: string;
}
/** What a block pays in a year of the plan, and all coins at the end of that year. */
export interface Emission { year: number; blockReward: Amount; supply: Amount }
export interface Overview {
  network: Network;
  blueScore: number; daaScore: number; time: number; hashrate: number; supply: Amount; blockReward: Amount;
  blocks: number; transactions: number; payments: number; addresses: number; mempoolSize: number;
  nextReduction: { nextHalvingTimestamp: number; nextHalvingAmount: number } | null;
  price: number | null;
  index: { isReady: boolean; isAtTip: boolean; problem: string; historyStart: number };
  /** Whether the backend makes packages for forks too. */
  makesForks: boolean;
}
export interface BlockSummary {
  hash: string; parents: string[]; selectedParent: string; blueScore: number; daaScore: number; timestamp: number;
  difficulty: number; txCount: number; minerAddress: string; minerData: string;
  isMerged: boolean; isChainBlock: boolean; isRed: boolean;
}
export interface Block {
  header: {
    version: number; timestamp: number; bits: number; nonce: string; daaScore: number; blueScore: number; blueWork: string;
    parents: { parentHashes: string[] }[]; hashMerkleRoot: string; acceptedIdMerkleRoot: string; utxoCommitment: string; pruningPoint: string;
  };
  verboseData: {
    hash: string; difficulty: number; selectedParentHash: string; transactionIds: string[]; childrenHashes: string[];
    mergeSetBluesHashes: string[]; mergeSetRedsHashes: string[]; isChainBlock: boolean;
  };
  explorer?: { mergedBy: string; isRed: boolean; confirmations: number; minerAddress: string; minerData: string };
}
export interface Input {
  index: number; previous_outpoint_hash: string; previous_outpoint_index: number;
  previous_outpoint_address?: string; previous_outpoint_amount?: Amount;
  /** Such as ML-DSA-87. Missing when the scripts do not tell. multisig is how many keys had to sign, such as 2 of 3. */
  signature_type?: string; multisig?: string;
}
export interface Output {
  index: number; amount: Amount; script_public_key: string; script_public_key_address: string; spent_by?: string;
}
export interface Transaction {
  transaction_id: string; hash?: string; mass?: string; block_hash?: string[]; block_time?: number; is_accepted?: boolean;
  accepting_block_hash?: string; accepting_block_time?: number; is_coinbase?: boolean; is_in_mempool?: boolean;
  confirmations?: number; fee?: Amount; payload?: string; inputs?: Input[]; outputs?: Output[];
}
export interface TransactionSummary {
  transaction_id: string; time: number; amount: Amount; fee: Amount; inputs: number; outputs: number; confirmations: number; is_coinbase: boolean;
  signature_types?: string[];
}
export interface Address {
  address: string; type: string; tag: string; balance: Amount; coins: number; transactions: number; received: Amount; sent: Amount;
  firstSeen: number; lastSeen: number; yesterdayBalance: Amount;
}
export interface HistoryEntry {
  transaction_id: string; time: number; received: Amount; sent: Amount; confirmations: number; is_coinbase: boolean;
}
export interface Pending { transaction_id: string; received: Amount; is_sending: boolean; fee: Amount }
export interface Holder { rank: number; address: string; tag: string; balance: Amount; yesterdayBalance: Amount }
export interface StatsPoint {
  time: number; blocks: number; redBlocks: number; transactions: number; payments: number; fees: Amount; hashrate: number; supply: Amount;
}

export class ApiError extends Error {
  constructor(readonly status: number, message: string) { super(message); }
}

/** JSON.parse that keeps whole numbers of 16 digits and more as text, because a number would round them. */
export function parse(text: string): unknown {
  return JSON.parse(text.replace(/"(?:[^"\\]|\\.)*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g,
    (token) => (/^-?\d{16,}$/.test(token) ? `"${token}"` : token)));
}

export type Get = <T>(path: string, body?: unknown) => Promise<T>;

export const getFrom = (base: string): Get => async <T,>(path: string, body?: unknown) => {
  let response: Response;
  let text: string;
  try {
    response = await fetch(base + path, {
      signal: AbortSignal.timeout(30_000),
      ...(body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
    });
    text = await response.text();
  } catch {
    throw new ApiError(502, 'The explorer does not answer right now. Try again in a moment.');
  }
  let value: unknown;
  try {
    value = parse(text);
  } catch {
    throw new ApiError(502, 'The explorer gave an answer that this page cannot read. Try again in a moment.');
  }
  if (!response.ok) throw new ApiError(response.status, (value as { detail?: string } | null)?.detail ?? 'Something went wrong.');
  return value as T;
};
