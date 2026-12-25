import { Get, Output } from "./api";

export interface Instruction { offset: number; opcode: string; data?: string; meaning: string }
export interface Script {
  role: 'signature' | 'output' | 'redeem'; version: number; type?: string; address?: string; hex: string;
  instructions: Instruction[]; problem?: string;
}
/** An instruction that ran. kept is how many items at the bottom of the stack stayed, pushed is what is above them now. */
export interface Step {
  script: number; instruction: number; isSkipped?: boolean; kept: number; pushed: string[]; altKept: number; altPushed: string[];
}
export interface Analysis {
  scripts: Script[]; steps: Step[]; isShortened: boolean;
  result: { status: 'valid' | 'invalid' | 'unknown' | 'output'; code?: string; message?: string };
  input?: {
    transactionId: string; index: number; coin?: Output & { transaction_id: string }; sequence: string; lockTime: string;
    sigOpCount: number; countedSigOps?: number; isAccepted: boolean;
  };
}

/** Hex as people paste it: with spaces, line breaks and 0x. */
export const cleanHex = (text: string) => text.replace(/\s+/g, '').replace(/^0x/i, '');

export const analyze = (get: Get, output: string, signature: string) => (
  get<Analysis>('/scripts/analyze', { scriptPublicKey: cleanHex(output), signatureScript: cleanHex(signature) })
);

export interface Stacks { stack: string[]; alt: string[] }

/** Both stacks before anything ran, and after every step. */
export function stacksOf(steps: Step[]): Stacks[] {
  const all: Stacks[] = [{ stack: [], alt: [] }];
  for (const step of steps) {
    const { stack, alt } = all[all.length - 1];
    all.push({ stack: [...stack.slice(0, step.kept), ...step.pushed], alt: [...alt.slice(0, step.altKept), ...step.altPushed] });
  }
  return all;
}

/** The number the engine takes an item for: little endian, with the sign in the highest bit. Longer items are no numbers. */
export function numberOf(item: string): number | undefined {
  const bytes = item.match(/../g) ?? [];
  if (bytes.length > 4) return undefined;
  if (bytes.length === 0) return 0;
  const digits = bytes.map((byte) => parseInt(byte, 16));
  const last = digits.length - 1;
  const isNegative = digits[last] >= 0x80;
  digits[last] %= 0x80;
  const size = digits.reduceRight((sum, digit) => sum * 256 + digit, 0);
  return isNegative && size !== 0 ? -size : size;
}
