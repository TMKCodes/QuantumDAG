import { PointerEvent, useEffect, useRef, useState } from "react";
import { formatDay, formatTime } from "./format";

export interface ChartPoint { time: number; value: number }
interface Props {
  title: string; note?: string; points: ChartPoint[]; kind: 'bars' | 'line';
  /** Milliseconds from one point to the next */
  step: number;
  /** With as many digits as given, or as it sees fit */
  format: (value: number, digits?: number) => string;
}
const height = 200;
const margin = { left: 58, right: 10, top: 12, bottom: 26 };
const day = 86_400_000;

/** Round numbers from 0 (or from the lowest value, when all are close together) up to the highest value. */
export function ticksFor(lowest: number, highest: number): number[] {
  if (highest <= lowest) return highest > 0 ? [0, highest] : [0, 1];
  const start = lowest;
  const rough = (highest - start) / 3;
  const magnitude = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 2.5, 5, 10].find((factor) => factor * magnitude >= rough)! * magnitude;
  const ticks = [];
  for (let i = Math.floor(start / step); ; i++) {
    ticks.push(i * step);
    if (i * step >= highest) return ticks;
  }
}

/** The numbers beside the lines, which are round, so more digits only show when they are needed. */
export function labelsFor(ticks: number[], format: Props['format']): string[] {
  for (let digits = 6; ; digits++) {
    const labels = ticks.map((tick) => format(tick, digits));
    if (new Set(labels).size === ticks.length || digits === 15) return labels;
  }
}

/** One measure over time, with the same numbers as a table below it. */
export function Chart({ title, note, points, kind, step, format }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(480);
  const [pointed, setPointed] = useState<number>();
  useEffect(() => {
    const observer = new ResizeObserver(([entry]) => setWidth(Math.max(200, Math.round(entry.contentRect.width))));
    observer.observe(box.current!);
    return () => observer.disconnect();
  }, []);
  const label = (time: number) => (step >= day ? formatDay(time) : formatTime(time).replace(':00 UTC', ' UTC'));

  if (points.length === 0) return <section className="chart"><h2>{title}</h2><p className="empty">There is nothing to show for this time yet.</p></section>;

  const values = points.map(({ value }) => value);
  const highest = Math.max(...values);
  const lowest = Math.min(...values);
  // Bars have to start at 0; a line may show a small change of a large number
  const ticks = ticksFor(kind === 'line' && lowest > highest * 0.5 ? lowest : 0, highest);
  const labels = labelsFor(ticks, format);
  const [bottom, top] = [ticks[0], ticks[ticks.length - 1]];
  const first = points[0].time;
  const slots = Math.round((points[points.length - 1].time - first) / step) + 1;
  const plotWidth = width - margin.left - margin.right;
  const slotWidth = plotWidth / slots;
  const x = (time: number) => margin.left + ((time - first) / step + 0.5) * slotWidth;
  const y = (value: number) => height - margin.bottom - ((value - bottom) / (top - bottom)) * (height - margin.top - margin.bottom);
  const line = points.map(({ time, value }) => `L${x(time)},${y(value)}`).join('');
  const barWidth = Math.min(24, Math.max(1, slotWidth - 2));
  const isShown = pointed !== undefined && pointed < points.length ? points[pointed] : undefined;

  const point = (event: PointerEvent<SVGSVGElement>) => {
    const at = event.clientX - event.currentTarget.getBoundingClientRect().left;
    let nearest = 0;
    points.forEach(({ time }, index) => { if (Math.abs(x(time) - at) < Math.abs(x(points[nearest].time) - at)) nearest = index; });
    setPointed(nearest);
  };
  return (
    <section className="chart">
      <h2>{title}</h2>
      <p className="reading">
        <strong>{format((isShown ?? points[points.length - 1]).value)}</strong> {label((isShown ?? points[points.length - 1]).time)}
      </p>
      <div ref={box}>
        <svg width="100%" height={height} viewBox={`0 0 ${width} ${height}`} aria-hidden="true" onPointerMove={point} onPointerDown={point} onPointerLeave={() => setPointed(undefined)}>
          {ticks.map((tick, index) => (
            <g key={tick}>
              <line className="grid" x1={margin.left} x2={width - margin.right} y1={y(tick)} y2={y(tick)} />
              <text x={margin.left - 8} y={y(tick) + 4} textAnchor="end">{labels[index]}</text>
            </g>
          ))}
          {kind === 'bars'
            ? points.map(({ time, value }, index) => value > 0 && (
              <path key={time} className={index === pointed ? 'bar pointed' : 'bar'} d={bar(x(time) - barWidth / 2, y(value), barWidth, y(0))} />
            ))
            : <>
              <path className="area" d={`M${x(first)},${y(bottom)}${line}L${x(points[points.length - 1].time)},${y(bottom)}Z`} />
              <path className="line" d={line.replace('L', 'M')} />
            </>}
          {isShown && <line className="cursor" x1={x(isShown.time)} x2={x(isShown.time)} y1={margin.top} y2={height - margin.bottom} />}
          {kind === 'line' && <circle cx={x((isShown ?? points[points.length - 1]).time)} cy={y((isShown ?? points[points.length - 1]).value)} r={5} />}
          <text x={points.length > 1 ? margin.left : x(first)} y={height - 6} textAnchor={points.length > 1 ? undefined : 'middle'}>{label(first)}</text>
          {points.length > 1 && <text x={width - margin.right} y={height - 6} textAnchor="end">{label(points[points.length - 1].time)}</text>}
        </svg>
      </div>
      {note && <p className="hint">{note}</p>}
      <details>
        <summary>Show as a table</summary>
        <div className="scroll">
          <table>
            <caption>{title}</caption>
            <thead><tr><th scope="col">From</th><th scope="col" className="number">Value</th></tr></thead>
            <tbody>{points.toReversed().map(({ time, value }) => <tr key={time}><td>{label(time)}</td><td className="number">{format(value)}</td></tr>)}</tbody>
          </table>
        </div>
      </details>
    </section>
  );
}

/** A bar with a rounded top that stands on the baseline. */
function bar(x: number, top: number, width: number, base: number): string {
  const radius = Math.min(4, width / 2, base - top);
  return `M${x},${base}V${top + radius}Q${x},${top} ${x + radius},${top}H${x + width - radius}Q${x + width},${top} ${x + width},${top + radius}V${base}Z`;
}
