type Point = [x: number, y: number];
const size = 22;

const mainRows = [[52], [30, 78], [54], [26, 62, 98], [40, 82], [58], [30, 80], [54], [24, 60, 96], [44, 84], [56], [30, 78], [54], [34, 74]];
const branchRows = [[156], [138, 186], [160], [140, 182], [150, 196], [168], [146, 190], [168]];
const main = mainRows.map((ys, index) => ys.map((y): Point => [20 + index * 90, y + 26]));
const branch = branchRows.map((ys, index) => ys.map((y): Point => [490 + index * 90, y + 10]));
const forksFrom = main[4];

function Column({ blocks, parents, className }: { blocks: Point[]; parents: Point[]; className: string }) {
  return (
    <g className={className}>
      {blocks.flatMap(([x, y]) => parents.map(([fromX, fromY]) => (
        <line key={`${x},${y},${fromX},${fromY}`} x1={fromX + size / 2} y1={fromY} x2={x - size / 2} y2={y} />
      )))}
      {blocks.map(([x, y]) => <rect key={`${x},${y}`} x={x - size / 2} y={y - size / 2} width={size} height={size} rx={4} />)}
    </g>
  );
}

/** QuantumDAG's blocks, and the visitor's branch, of which the first `done` parts (of 8) exist. */
export function Dag({ name, done }: { name: string; done: number }) {
  return (
    <div className="dag" aria-hidden="true">
      <svg viewBox="0 0 1204 250" preserveAspectRatio="xMidYMid slice">
        {main.map((blocks, index) => <Column key={index} blocks={blocks} parents={main[index - 1] ?? []} className="main" />)}
        {branch.map((blocks, index) => (
          <Column key={index} blocks={blocks} parents={branch[index - 1] ?? forksFrom} className={index < done ? "branch" : "branch waiting"} />
        ))}
        <text x={12} y={26}>QuantumDAG</text>
        <text x={455} y={240} className="fork-name">{name.trim() || "Your fork"}</text>
      </svg>
    </div>
  );
}
