import { createContext, ReactNode, useContext, useEffect, useRef, useState } from "react";
import { BlockSummary, Get, getFrom, Overview, parse } from "./api";

/** What every page knows. */
export interface Site {
  overview: Overview;
  /** The time, which starts as the server's so that both write the same page first. */
  now: number;
}
const SiteContext = createContext<Site | null>(null);
export const SiteProvider = ({ value, children }: { value: Site; children: ReactNode }) => <SiteContext value={value}>{children}</SiteContext>;
export const useSite = () => useContext(SiteContext)!;

export const browserGet: Get = getFrom('/api');

export function useNow(start: number): number {
  const [now, setNow] = useState(start);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return now;
}

export interface Newest<T> { data: T; isPaused: boolean; isLost: boolean; setPaused: (isPaused: boolean) => void }

/** Loads a list again every second, unless the reader paused it or looks at something else. */
export function useNewest<T>(first: T, load: () => Promise<T>, isOn: boolean): Newest<T> {
  const [data, setData] = useState(first);
  const [isPaused, setPaused] = useState(false);
  const [isLost, setLost] = useState(false);
  const latestLoad = useRef(load);
  useEffect(() => { latestLoad.current = load; });
  useEffect(() => {
    if (!isOn || isPaused) return undefined;
    let isStopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const next = async () => {
      if (!document.hidden) {
        try {
          const newest = await latestLoad.current();
          if (isStopped) return;
          setData(newest);
          setLost(false);
        } catch {
          if (!isStopped) setLost(true);
        }
      }
      // Only now, so that a slow answer is not asked for twice
      if (!isStopped) timer = setTimeout(next, 1000);
    };
    timer = setTimeout(next, 1000);
    return () => { isStopped = true; clearTimeout(timer); };
  }, [isOn, isPaused]);
  return { data, isPaused, isLost, setPaused };
}

export interface ChainEvent {
  removed: string[];
  added: { hash: string; blueScore: number; merged: { hash: string; isRed: boolean }[] }[];
}
export interface LiveHandlers {
  onBlock: (block: BlockSummary) => void;
  onChain: (event: ChainEvent) => void;
  onOverview: (overview: Overview) => void;
  onOpen: (isOpen: boolean) => void;
}

/** Listens to the explorer's events until the returned function is called. */
export function listen(handlers: LiveHandlers): () => void {
  const source = new EventSource('/api/live');
  const on = <T,>(name: string, handle: (value: T) => void) => source.addEventListener(name, (event) => handle(parse((event as MessageEvent<string>).data) as T));
  on('block', handlers.onBlock);
  on('chain', handlers.onChain);
  on('overview', handlers.onOverview);
  source.addEventListener('open', () => handlers.onOpen(true));
  source.addEventListener('error', () => handlers.onOpen(false));
  return () => source.close();
}
