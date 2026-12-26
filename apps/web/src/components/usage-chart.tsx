"use client";

import { useEffect, useRef, useState } from "react";
import { between, later, steps, unbroken } from "@/lib/chart";
import { day as inWords, type UsedDay } from "@/lib/platform";
import { size } from "@/lib/storage";
import { Fold } from "./ui/fold";
import styles from "./ui.module.css";
import { Empty } from "./ui/text";

const height = 220;
const edge = { top: 12, right: 12, bottom: 28, left: 68 };

const about = (d: UsedDay) => `${size(d.stored)} in ${d.files === 1 ? "1 file" : `${d.files.toLocaleString("en")} files`}, ${d.people === 1 ? "1 person" : `${d.people.toLocaleString("en")} people`}`;

/** What was stored on each of the last days. */
export function UsageChart({ days, span, today }: { days: UsedDay[]; span: number; today: string }) {
  const plot = useRef<SVGSVGElement>(null);
  const [width, setWidth] = useState(640); // until the browser says how much room there is
  const [chosen, setChosen] = useState<number | null>(null);

  useEffect(() => {
    if (!plot.current) {
      return;
    }
    const watch = new ResizeObserver(([entry]) => entry && setWidth(Math.max(240, entry.contentRect.width)));
    watch.observe(plot.current);
    return () => watch.disconnect();
  }, []);

  const last = days.at(-1);
  if (!last) {
    return <Empty>Nothing was measured in this time.</Empty>;
  }
  const first = later(today, 1 - span);
  const lines = steps(Math.max(...days.map((d) => d.stored)));
  const top = lines.at(-1) ?? 1;
  const x = (day: string) => edge.left + (between(first, day) / Math.max(span - 1, 1)) * (width - edge.left - edge.right);
  const y = (stored: number) => height - edge.bottom - (stored / top) * (height - edge.top - edge.bottom);
  const shown = days[chosen ?? days.length - 1] ?? last;
  const parts = unbroken(days);

  function point(event: React.PointerEvent<SVGSVGElement>) {
    const at = event.clientX - event.currentTarget.getBoundingClientRect().left;
    setChosen(days.reduce((best, d, i) => (Math.abs(x(d.day) - at) < Math.abs(x((days[best] ?? d).day) - at) ? i : best), 0));
  }

  function key(event: React.KeyboardEvent) {
    const now = chosen ?? days.length - 1;
    const to = { ArrowLeft: now - 1, ArrowRight: now + 1, Home: 0, End: days.length - 1 }[event.key];
    if (to !== undefined) {
      event.preventDefault();
      setChosen(Math.min(days.length - 1, Math.max(0, to)));
    }
  }

  return (
    <div className={styles.chart}>
      <p className={styles.readout} role="status"><strong>{about(shown)}</strong> <span>{inWords(shown.day)}</span></p>
      <svg
        ref={plot} viewBox={`0 0 ${width} ${height}`} height={height} tabIndex={0} role="group"
        aria-label={`Storage by day, ${span} days. The arrow keys choose a day.`}
        onPointerMove={point} onPointerDown={point} onPointerLeave={() => setChosen(null)} onKeyDown={key} onBlur={() => setChosen(null)}
      >
        <g aria-hidden="true">
          {lines.map((stored) => (
            <g key={stored}>
              <line className={styles.grid} x1={edge.left} x2={width - edge.right} y1={y(stored)} y2={y(stored)} />
              <text x={edge.left - 10} y={y(stored) + 4} textAnchor="end">{stored === 0 ? "0" : size(stored)}</text>
            </g>
          ))}
          <text x={edge.left} y={height - 6}>{inWords(first)}</text>
          <text x={width - edge.right} y={height - 6} textAnchor="end">{inWords(today)}</text>
          {parts.map((part) => {
            const line = part.map((d) => `${x(d.day)},${y(d.stored)}`).join(" ");
            const [from, to] = [part[0] ?? last, part.at(-1) ?? last];
            return part.length === 1 ? <circle key={from.day} className={styles.dot} cx={x(from.day)} cy={y(from.stored)} r={3} /> : (
              <g key={from.day}>
                <polygon className={styles.area} points={`${x(from.day)},${y(0)} ${line} ${x(to.day)},${y(0)}`} />
                <polyline className={styles.line} points={line} />
              </g>
            );
          })}
          {chosen !== null && <line className={styles.cross} x1={x(shown.day)} x2={x(shown.day)} y1={edge.top} y2={height - edge.bottom} />}
          <circle className={styles.dot} cx={x(shown.day)} cy={y(shown.stored)} r={5} />
        </g>
      </svg>
      <Fold title="All days as a table">
        <div className={styles.wide} tabIndex={0} role="region" aria-label="All days">
          <table>
            <thead><tr><th scope="col">Day</th><th scope="col">Stored</th><th scope="col">Files</th><th scope="col">People</th></tr></thead>
            <tbody>
              {days.toReversed().map((d) => (
                <tr key={d.day}><th scope="row">{inWords(d.day)}</th><td>{size(d.stored)}</td><td>{d.files.toLocaleString("en")}</td><td>{d.people.toLocaleString("en")}</td></tr>
              ))}
            </tbody>
          </table>
        </div>
      </Fold>
    </div>
  );
}
