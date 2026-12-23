import { Amount } from "./api";

const sompiPerCoin = 100_000_000n;

/** Always the same language, so that the server and every browser write the same. */
export const formatNumber = (value: number, digits = 0) => value.toLocaleString('en-US', { maximumFractionDigits: digits });

/** Sompi as coins, exact unless a number of decimals is given. */
export function formatCoins(amount: Amount, decimals = 8): string {
  let sompi = BigInt(amount);
  const sign = sompi < 0n ? '-' : '';
  if (sompi < 0n) sompi = -sompi;
  const unit = 10n ** BigInt(8 - decimals);
  sompi = ((sompi + unit / 2n) / unit) * unit;
  const fraction = (sompi % sompiPerCoin).toString().padStart(8, '0').replace(/0+$/, '');
  return sign + (sompi / sompiPerCoin).toLocaleString('en-US') + (fraction && `.${fraction}`);
}

export const toCoins = (amount: Amount) => Number(amount) / Number(sompiPerCoin);

export function formatCompact(value: number, digits = 3): string {
  return value.toLocaleString('en-US', { notation: 'compact', maximumSignificantDigits: digits });
}

export function formatHashrate(value: number, digits = 3): string {
  const units = ['H/s', 'kH/s', 'MH/s', 'GH/s', 'TH/s', 'PH/s', 'EH/s', 'ZH/s'];
  let unit = 0;
  while (value >= 999.5 && unit < units.length - 1) {
    value /= 1000;
    unit++;
  }
  return `${value.toLocaleString('en-US', { maximumSignificantDigits: digits })} ${units[unit]}`;
}

export const formatShare = (part: Amount, whole: Amount) => {
  if (Number(whole) === 0) return '0%';
  const share = Number(part) / Number(whole);
  return share > 0 && share < 0.0001 ? 'under 0.01%' : `${formatNumber(share * 100, 2)}%`;
};

export const formatTime = (time: number) => `${new Date(time).toISOString().slice(0, 19).replace('T', ' ')} UTC`;
export const formatDay = (time: number) => new Date(time).toLocaleDateString('en-US', { timeZone: 'UTC', month: 'short', day: 'numeric', year: 'numeric' });

export function formatAge(milliseconds: number): string {
  const seconds = Math.max(0, Math.floor(milliseconds / 1000));
  for (const [size, name] of [[86400, 'day'], [3600, 'hour'], [60, 'minute']] as const) {
    if (seconds >= size) {
      const count = Math.floor(seconds / size);
      return `${count} ${name}${count === 1 ? '' : 's'} ago`;
    }
  }
  return `${seconds} s ago`;
}

export const shorten = (text: string) => {
  const start = text.indexOf(':') + 1;
  return text.length - start <= 18 ? text : `${text.slice(0, start + 8)}…${text.slice(-8)}`;
};

export const plural = (count: number, one: string, many = `${one}s`) => `${formatNumber(count)} ${count === 1 ? one : many}`;
