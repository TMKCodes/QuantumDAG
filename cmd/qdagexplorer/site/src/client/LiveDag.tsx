import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { BlockSummary } from "./api";
import { plural, shorten } from "./format";
import { blockState, State, stateNames } from "./parts";
import { ChainEvent } from "./site";

/** Those of the band the picture is on, see .stage in style.css. */
const colors = { chain: '#ffc83d', main: '#8297ff', red: '#ff6a93', band: '#1c1560' };
const size = 18;
const laneHeight = 36;
/** From one generation of blocks to the next. */
const columnWidth = 42;

/** How many milliseconds the picture takes to cover most of the way to a new block. Blocks come irregularly, and it moves smoothly. */
const followTime = 350;
/** The same for a block that moves to another lane. */
const laneTime = 90;
/** How many milliseconds the ring around a new block takes to spread and fade. */
const ringTime = 900;
/** More blocks than the widest window shows. In a tab that is not looked at nothing is drawn, so nothing would leave otherwise. */
const maxBlocks = 1000;

/** The place of the newest block, left of the right edge: at ten generations a second the picture is some 150 pixels behind it. */
const rightMargin = (width: number) => Math.min(150, width / 4);

interface Drawn {
  block: BlockSummary; shownAt: number;
  column: number;
  /** 0 is the middle, negative is above it. */
  lane: number;
  /** Where the block is on its way to its lane. */
  drawnLane: number;
}

/**
 * The newest blocks, from left to right, each connected to the blocks it was built on. A block's column is one more than the
 * last of its parents' columns. So blocks in one column are parallel, and are drawn above each other, and every link goes to
 * the right. The selected chain has at most one block in a column, and is the straight line in the middle.
 */
export class DagPicture {
  readonly blocks = new Map<string, Drawn>();
  private readonly columns = new Map<number, Drawn[]>();
  private newest = 0;
  /** The side the last block beside the chain went to, for the next one to go to the other. */
  private side = 1;
  /** The highest DAA score that has left the picture. */
  private left = -1;
  /** The column at the picture's right side, and when that was worked out. */
  private reached: { column: number; at: number } | undefined;
  private lanesMovedAt: number | undefined;
  /** The column to stay at. Set while the visitor points at a block, which would run away otherwise. */
  frozenAt: number | undefined;

  /** The number of lanes on each side of the chain. */
  constructor(private lanes = 2) {}

  setHeight(height: number) { this.lanes = Math.max(1, Math.floor((height - size) / 2 / laneHeight)); }

  private columnFor(block: BlockSummary): number {
    const parents = block.parents.map((hash) => this.blocks.get(hash));
    const afterParents = Math.max(-Infinity, ...parents.map((parent) => (parent ? parent.column + 1 : -Infinity)));
    if (!this.blocks.size || (parents.length && parents.every(Boolean))) return Math.max(afterParents, this.blocks.size ? -Infinity : 0);
    // A parent is not in the picture: the block belongs near the one with the closest DAA score below its own
    let before: Drawn | undefined;
    let first = Infinity;
    for (const drawn of this.blocks.values()) {
      first = Math.min(first, drawn.column);
      if (drawn.block.daaScore <= block.daaScore && drawn.block.daaScore >= (before?.block.daaScore ?? 0)) before = drawn;
    }
    if (!before) return Math.max(afterParents, first - 1);
    // Blocks are missing between them, and that shows as a gap
    const gap = block.daaScore - before.block.daaScore > 10 ? 2 : 0;
    return Math.max(afterParents, before.column + gap);
  }

  /** A free lane beside the chain, as near to it as possible. */
  private laneBeside(drawn: Drawn): number {
    const taken = new Set(this.columns.get(drawn.column)!.filter((other) => other !== drawn).map(({ lane }) => lane));
    const other = -this.side;
    let lane = other * this.lanes;
    for (let i = 2 * this.lanes - 1; i >= 0; i--) {
      const candidate = (i % 2 ? -other : other) * (1 + Math.floor(i / 2));
      if (!taken.has(candidate)) lane = candidate;
    }
    this.side = Math.sign(lane);
    return lane;
  }

  /** The middle is for the chain, and for a new block that is likely to be its next one. */
  private setLane(drawn: Drawn) {
    const { block, column } = drawn;
    const inMiddle = this.columns.get(column)!.find((other) => other !== drawn && other.lane === 0);
    const isNext = blockState(block) === 'new' && !inMiddle && this.blocks.get(block.selectedParent)?.lane === 0;
    if (block.isChainBlock || isNext) {
      drawn.lane = 0;
      if (inMiddle && !inMiddle.block.isChainBlock) inMiddle.lane = this.laneBeside(inMiddle);
    } else if (drawn.lane === 0) {
      drawn.lane = this.laneBeside(drawn);
    }
  }

  private putIn(drawn: Drawn, column: number) {
    this.takeOut(drawn);
    drawn.column = column;
    const others = this.columns.get(column);
    if (others) others.push(drawn);
    else this.columns.set(column, [drawn]);
    this.newest = this.blocks.size === 1 ? column : Math.max(this.newest, column);
    drawn.lane = 0;
    this.setLane(drawn);
  }

  private takeOut(drawn: Drawn) {
    const others = this.columns.get(drawn.column)?.filter((other) => other !== drawn);
    if (others?.length) this.columns.set(drawn.column, others);
    else if (others) this.columns.delete(drawn.column);
  }

  private remove(drawn: Drawn) {
    this.takeOut(drawn);
    this.blocks.delete(drawn.block.hash);
    this.left = Math.max(this.left, drawn.block.daaScore);
  }

  add(block: BlockSummary, now: number, isNew = true) {
    const known = this.blocks.get(block.hash);
    if (known) {
      // A list has the block's state too, and an event for that can have been missed
      if (!isNew) {
        known.block = { ...block };
        this.setLane(known);
      }
      return;
    }
    if (block.daaScore <= this.left) return;
    const column = this.columnFor(block);
    const drawn: Drawn = { block: { ...block }, column, lane: 0, drawnLane: 0, shownAt: isNew ? now : 0 };
    this.blocks.set(block.hash, drawn);
    this.putIn(drawn, column);
    drawn.drawnLane = drawn.lane;
    // Blocks that were missing come after the ones built on them, which then have to make room
    if (!isNew) {
      const moved = [drawn];
      for (const parent of moved) {
        for (const child of this.blocks.values()) {
          if (child.column > parent.column || !child.block.parents.includes(parent.block.hash)) continue;
          this.putIn(child, parent.column + 1);
          moved.push(child);
        }
      }
    }
    if (this.blocks.size > maxBlocks) this.remove(this.blocks.values().next().value!);
  }

  change(event: ChainEvent) {
    const changed = new Set<Drawn>();
    const update = (hash: string, state: Partial<BlockSummary>) => {
      const drawn = this.blocks.get(hash);
      if (!drawn) return;
      Object.assign(drawn.block, state);
      changed.add(drawn);
    };
    for (const hash of event.removed) update(hash, { isChainBlock: false });
    for (const added of event.added) {
      update(added.hash, { isChainBlock: true });
      for (const { hash, isRed } of added.merged) update(hash, { isMerged: true, isRed });
    }
    // Only now, so that a block that left the chain does not hold the middle against the one that replaces it
    for (const drawn of changed) this.setLane(drawn);
  }

  /** The column the picture has reached: it follows the newest block, and stops when there is no new one. */
  columnAt(now: number): number {
    if (!this.blocks.size) return this.newest;
    this.reached ??= { column: this.newest, at: now };
    const passed = Math.max(0, now - this.reached.at);
    this.reached.at = now;
    if (this.frozenAt !== undefined) return this.frozenAt;
    this.reached.column += (this.newest - this.reached.column) * (1 - Math.exp(-passed / followTime));
    return this.reached.column;
  }

  private moveLanes(now: number, isStill: boolean) {
    const passed = Math.max(0, now - (this.lanesMovedAt ?? now));
    this.lanesMovedAt = now;
    const part = isStill ? 1 : 1 - Math.exp(-passed / laneTime);
    for (const drawn of this.blocks.values()) drawn.drawnLane += (drawn.lane - drawn.drawnLane) * part;
  }

  position({ column, drawnLane }: Drawn, reached: number, width: number, height: number): [x: number, y: number] {
    return [width - rightMargin(width) - (reached - column) * columnWidth, height / 2 + drawnLane * laneHeight];
  }

  at(x: number, y: number, now: number, width: number, height: number): BlockSummary | undefined {
    const reached = this.columnAt(now);
    let nearest: BlockSummary | undefined;
    let nearestDistance = size * 1.3;
    for (const drawn of this.blocks.values()) {
      const [blockX, blockY] = this.position(drawn, reached, width, height);
      const distance = Math.max(Math.abs(blockX - x), Math.abs(blockY - y));
      if (distance < nearestDistance) [nearest, nearestDistance] = [drawn.block, distance];
    }
    return nearest;
  }

  draw(context: CanvasRenderingContext2D, width: number, height: number, now: number, pointedAt?: string, isStill = false) {
    const reached = this.columnAt(now);
    this.moveLanes(now, isStill);
    context.clearRect(0, 0, width, height);
    const positions = new Map<string, [number, number]>();
    for (const [hash, drawn] of this.blocks) {
      const position = this.position(drawn, reached, width, height);
      // Nothing that is drawn reaches this far any more
      if (position[0] < -width / 2 && this.frozenAt === undefined) this.remove(drawn);
      else positions.set(hash, position);
    }
    // The chain last, over the other links
    for (const isChain of [false, true]) {
      for (const [hash, [x, y]] of positions) {
        const { block, column, lane } = this.blocks.get(hash)!;
        for (const parent of block.parents) {
          const from = positions.get(parent);
          if (!from || isChain !== (block.isChainBlock && parent === block.selectedParent)) continue;
          context.globalAlpha = hash === pointedAt || parent === pointedAt ? 1 : isChain ? 0.9 : 0.5;
          context.strokeStyle = isChain ? colors.chain : colors.main;
          context.lineWidth = isChain ? 3 : 1.5;
          context.beginPath();
          context.moveTo(from[0], from[1]);
          const middle = (from[0] + x) / 2;
          const { column: fromColumn, lane: fromLane } = this.blocks.get(parent)!;
          if (lane === fromLane && lane !== 0 && column - fromColumn > 1) {
            // Around the blocks between them, on the side away from the chain
            const bend = Math.sign(lane) * laneHeight * 0.9;
            context.bezierCurveTo(from[0] + columnWidth / 2, from[1] + bend, x - columnWidth / 2, y + bend, x, y);
          } else {
            // Straight within a lane; to another one it leaves and arrives sideways
            context.bezierCurveTo(middle, from[1], middle, y, x, y);
          }
          context.stroke();
        }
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
    if (block) picture.frozenAt ??= picture.columnAt(now);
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
