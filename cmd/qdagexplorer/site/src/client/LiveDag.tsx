import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { BlockSummary } from "./api";
import { plural, shorten } from "./format";
import { blockState, State, stateNames } from "./parts";
import { ChainEvent } from "./site";

/** Those of the band the picture is on, see .stage in style.css. */
const colors = { chain: '#ffc83d', main: '#8297ff', red: '#ff6a93', band: '#1c1560' };
const size = 18;
const laneHeight = 34;
/** The room a block needs in its lane. */
const blockWidth = size + 7;

/** Far enough apart for a chain without parallel blocks to stay in one lane, as a straight line. */
export const stepFor = (blocksPerSecond: number) => Math.min(40, Math.max(blockWidth + 1, 140 / blocksPerSecond));
/** The place of the newest block, left of the right edge. */
const rightMargin = 60;
/** How many milliseconds the picture takes to cover most of the way to a new block. Blocks come irregularly, and it moves smoothly. */
const followTime = 500;
/** How many milliseconds the ring around a new block takes to spread and fade. */
const ringTime = 900;

interface Drawn { block: BlockSummary; lane: number; shownAt: number }

/**
 * The newest blocks by DAA score, from left to right, each connected to the blocks it was built on. The DAA score counts the
 * blocks in a block's past, so a block is always to the right of its parents. Timestamps are the miners' clocks and blue
 * scores leave out red blocks: neither has that order.
 */
export class DagPicture {
  readonly blocks = new Map<string, Drawn>();
  private newest = 0;
  /** The DAA score at the picture's right side, and when that was worked out. */
  private reached: { score: number; at: number } | undefined;
  /** The DAA score to stay at. Set while the visitor points at a block, which would run away otherwise. */
  frozenAt: number | undefined;

  constructor(readonly pixelsPerBlock: number, private lanes = 7) {}

  setHeight(height: number) { this.lanes = Math.max(1, Math.floor(height / laneHeight) - 1); }

  /** Lanes are counted from the middle: 0, 1, -1, 2, -2 and so on. */
  private freeLane(score: number): number {
    const gap = blockWidth / this.pixelsPerBlock;
    const taken = new Map<number, number>();
    for (const { block, lane } of this.blocks.values()) {
      const distance = Math.abs(block.daaScore - score);
      if (distance < (taken.get(lane) ?? gap)) taken.set(lane, distance);
    }
    let best = 0;
    for (let i = 0; i < this.lanes; i++) {
      const lane = i % 2 === 1 ? (i + 1) / 2 : 0 - i / 2;
      if (!taken.has(lane)) return lane;
      if (taken.get(lane)! > (taken.get(best) ?? 0)) best = lane;
    }
    return best;
  }

  add(block: BlockSummary, now: number, isNew = true) {
    const known = this.blocks.get(block.hash);
    if (known) {
      // A list has the block's state too, and an event for that can have been missed
      if (!isNew) known.block = { ...block };
      return;
    }
    this.blocks.set(block.hash, { block: { ...block }, lane: this.freeLane(block.daaScore), shownAt: isNew ? now : 0 });
    this.newest = Math.max(this.newest, block.daaScore);
  }

  change(event: ChainEvent) {
    const update = (hash: string, state: Partial<BlockSummary>) => {
      const drawn = this.blocks.get(hash);
      if (drawn) Object.assign(drawn.block, state);
    };
    for (const hash of event.removed) update(hash, { isChainBlock: false });
    for (const added of event.added) {
      update(added.hash, { isChainBlock: true });
      for (const { hash, isRed } of added.merged) update(hash, { isMerged: true, isRed });
    }
  }

  /** The DAA score the picture has reached: it follows the newest block, and stops when there is no new one. */
  scoreAt(now: number): number {
    if (!this.blocks.size) return this.newest;
    this.reached ??= { score: this.newest, at: now };
    const passed = Math.max(0, now - this.reached.at);
    this.reached.at = now;
    if (this.frozenAt !== undefined) return this.frozenAt;
    this.reached.score += (this.newest - this.reached.score) * (1 - Math.exp(-passed / followTime));
    return this.reached.score;
  }

  position({ block, lane }: Drawn, score: number, width: number, height: number): [x: number, y: number] {
    return [width - rightMargin - (score - block.daaScore) * this.pixelsPerBlock, height / 2 + lane * laneHeight];
  }

  at(x: number, y: number, now: number, width: number, height: number): BlockSummary | undefined {
    const score = this.scoreAt(now);
    let nearest: BlockSummary | undefined;
    let nearestDistance = size * 1.3;
    for (const drawn of this.blocks.values()) {
      const [blockX, blockY] = this.position(drawn, score, width, height);
      const distance = Math.max(Math.abs(blockX - x), Math.abs(blockY - y));
      if (distance < nearestDistance) [nearest, nearestDistance] = [drawn.block, distance];
    }
    return nearest;
  }

  draw(context: CanvasRenderingContext2D, width: number, height: number, now: number, pointedAt?: string, isStill = false) {
    const score = this.scoreAt(now);
    context.clearRect(0, 0, width, height);
    const positions = new Map<string, [number, number]>();
    for (const [hash, drawn] of this.blocks) {
      const position = this.position(drawn, score, width, height);
      // Nothing that is drawn reaches this far any more
      if (position[0] < -width / 2 && this.frozenAt === undefined) this.blocks.delete(hash);
      else positions.set(hash, position);
    }
    for (const [hash, [x, y]] of positions) {
      const { block } = this.blocks.get(hash)!;
      for (const parent of block.parents) {
        const from = positions.get(parent);
        if (!from) continue;
        const isChain = block.isChainBlock && parent === block.selectedParent;
        context.globalAlpha = hash === pointedAt || parent === pointedAt ? 1 : isChain ? 0.9 : 0.5;
        context.strokeStyle = isChain ? colors.chain : colors.main;
        context.lineWidth = isChain ? 3 : 1.5;
        context.beginPath();
        context.moveTo(from[0], from[1]);
        // Straight within a lane; to another one it leaves and arrives sideways
        const middle = (from[0] + x) / 2;
        context.bezierCurveTo(middle, from[1], middle, y, x, y);
        context.stroke();
      }
    }
    context.globalAlpha = 1;
    for (const [hash, [x, y]] of positions) {
      const { block, shownAt } = this.blocks.get(hash)!;
      const grown = isStill ? 1 : Math.min(1, 0.3 + (now - shownAt) / 250);
      const side = size * grown * (hash === pointedAt ? 1.4 : 1);
      const state = blockState(block);
      const spread = (now - shownAt) / ringTime;
      if (!isStill && spread < 1) {
        const ring = size + 18 * spread;
        context.globalAlpha = 0.7 * (1 - spread);
        context.strokeStyle = colors.chain;
        context.lineWidth = 1.5;
        context.beginPath();
        context.roundRect(x - ring / 2, y - ring / 2, ring, ring, 4 + 6 * spread);
        context.stroke();
        context.globalAlpha = 1;
      }
      context.beginPath();
      context.roundRect(x - side / 2, y - side / 2, side, side, 4);
      context.fillStyle = { chain: colors.chain, merged: colors.main, red: colors.red, new: colors.band }[state];
      context.fill();
      if (state === 'new') {
        context.strokeStyle = colors.main;
        context.lineWidth = 2;
        context.stroke();
      }
    }
  }
}

/** The live picture on the front page. What it shows is in the table of the newest blocks too. */
export function LiveDag({ picture }: { picture: DagPicture }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const pointed = useRef<BlockSummary | undefined>(undefined);
  const [shown, setShown] = useState<BlockSummary>();
  const navigate = useNavigate();

  useEffect(() => {
    const element = canvas.current!;
    const context = element.getContext('2d')!;
    const isStill = window.matchMedia('(prefers-reduced-motion: reduce)');
    let lastDraw = 0;
    let frame = requestAnimationFrame(function draw() {
      frame = requestAnimationFrame(draw);
      const now = Date.now();
      if (isStill.matches && now - lastDraw < 1000) return;
      lastDraw = now;
      const { clientWidth: width, clientHeight: height } = element;
      const scale = window.devicePixelRatio || 1;
      if (element.width !== Math.round(width * scale) || element.height !== Math.round(height * scale)) {
        element.width = Math.round(width * scale);
        element.height = Math.round(height * scale);
        picture.setHeight(height);
      }
      context.setTransform(scale, 0, 0, scale, 0, 0);
      picture.draw(context, width, height, now, pointed.current?.hash, isStill.matches);
    });
    return () => cancelAnimationFrame(frame);
  }, [picture]);

  const point = (event: { clientX: number; clientY: number }) => {
    const box = canvas.current!.getBoundingClientRect();
    const now = Date.now();
    const block = picture.at(event.clientX - box.left, event.clientY - box.top, now, box.width, box.height);
    if (block) picture.frozenAt ??= picture.scoreAt(now);
    pointed.current = block;
    setShown(block);
  };
  const leave = () => {
    picture.frozenAt = undefined;
    pointed.current = undefined;
    setShown(undefined);
  };

  return (
    <div className="live-dag">
      <canvas ref={canvas} aria-hidden="true" className={shown ? 'pointing' : undefined}
        onPointerMove={(event) => { if (event.pointerType === 'mouse') point(event); }} onPointerLeave={leave}
        onClick={(event) => { point(event); if (pointed.current) navigate(`/blocks/${pointed.current.hash}`); }} />
      <p className="legend">
        {shown
          ? <><State state={blockState(shown)} /> <span>Block {shorten(shown.hash)} with {plural(shown.txCount, 'transaction')}, blue score {shown.blueScore.toLocaleString('en-US')}</span></>
          : (Object.keys(stateNames) as (keyof typeof stateNames)[]).map((state) => <State key={state} state={state} />)}
      </p>
    </div>
  );
}
