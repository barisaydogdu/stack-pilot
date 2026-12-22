import { useMemo, useState } from "react";
import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { Pause, Play } from "lucide-react";
import { Button } from "../../components/ui/button";
import {
  formats,
  metrics,
  missing,
  ranges,
  type History,
  type Metric,
  type Range,
  type Series,
} from "./api";
import "./monitoring.css";

export const maxSeries = 8;
const titles: Record<Metric, string> = {
  cpu_percent: "CPU",
  memory_bytes: "Memory",
  disk_read_rate: "Disk read",
  disk_write_rate: "Disk write",
  network_receive_rate: "Network receive",
  network_send_rate: "Network transmit",
};

export type Row = { t: number } & Record<string, number>;
// One row per time. Every uninterrupted run of a series is a line of its own,
// so a gap or a restart stays open while series with different intervals mix.
export function rows(series: Series[], metric: Metric) {
  const table = new Map<number, Row>();
  const lines: { key: string; id: string }[] = [];
  for (const s of series) {
    let key = "";
    for (const p of s.points ?? []) {
      if (!key || p.gap) {
        key = s.id + "#" + lines.length;
        lines.push({ key, id: s.id });
      }
      const value = p.values[metric]?.[0];
      if (value === undefined) continue;
      let row = table.get(p.t);
      if (!row) table.set(p.t, (row = { t: p.t }));
      row[key] = value;
    }
  }
  return { data: [...table.values()].sort((a, b) => a.t - b.t), lines };
}
// The last sample at or before a time, but never from before a gap.
export function sampleAt(s: Series, metric: Metric, t: number, reach: number) {
  const p = (s.points ?? []).filter((p) => p.t <= t).at(-1);
  return p && t - p.t <= reach ? p.values[metric]?.[0] : undefined;
}
export function summary(s: Series, metric: Metric) {
  const values = (s.points ?? []).flatMap((p) => {
    const v = p.values[metric];
    return v ? [v] : [];
  });
  if (!values.length) return null;
  return {
    latest: values[values.length - 1][0],
    peak: Math.max(...values.map((v) => v[2])),
    average: values.reduce((sum, v) => sum + v[0], 0) / values.length,
  };
}
// Binary steps keep ticks of byte values readable.
function ceiling(metric: Metric, peak: number) {
  if (metric === "cpu_percent") {
    const step = [5, 10, 25, 50, 100, 200, 400, 800, 1600];
    return step.find((s) => s >= peak * 1.1) ?? Math.ceil(peak / 1000) * 1000;
  }
  return 2 ** Math.ceil(Math.log2(Math.max(1024, peak * 1.1)));
}
const time = (t: number, seconds: boolean) =>
  new Date(t).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    ...(seconds ? { second: "2-digit" as const } : {}),
  });

function MetricChart({
  metric,
  history,
  color,
  hidden,
  toggle,
  note,
}: {
  metric: Metric;
  history: History;
  color: (id: string) => string;
  hidden: string[];
  toggle: (id: string) => void;
  note?: string;
}) {
  const series = history.series;
  const shown = series.filter((s) => !hidden.includes(s.id));
  const { data, lines } = useMemo(() => rows(series, metric), [series, metric]);
  const format = formats[metric];
  const peak = Math.max(0, ...shown.map((s) => summary(s, metric)?.peak ?? 0));
  const top = ceiling(metric, peak);
  const any = series.some((s) => summary(s, metric));
  return (
    <section className="chart" aria-label={titles[metric] + " history"}>
      <h3>
        {titles[metric]}
        {note && <small>{note}</small>}
      </h3>
      {any ? (
        <div className="chart-plot" aria-hidden="true">
          <ResponsiveContainer width="100%" height={168}>
            <LineChart
              data={data}
              margin={{ top: 8, right: 30, bottom: 0, left: 0 }}
              accessibilityLayer={false}
            >
              <CartesianGrid vertical={false} stroke="var(--border)" />
              <XAxis
                dataKey="t"
                type="number"
                domain={[history.from, history.to]}
                allowDataOverflow
                tickCount={5}
                tickFormatter={(t) =>
                  time(t, history.to - history.from <= 300000)
                }
                tick={{ fill: "var(--muted)", fontSize: 11 }}
                stroke="var(--line)"
                tickLine={false}
                minTickGap={24}
              />
              <YAxis
                domain={[0, top]}
                ticks={[0, top / 2, top]}
                tickFormatter={format}
                width={72}
                tick={{ fill: "var(--muted)", fontSize: 11 }}
                axisLine={false}
                tickLine={false}
              />
              <Tooltip
                isAnimationActive={false}
                cursor={{ stroke: "var(--muted)", strokeWidth: 1 }}
                content={({ active, label }) =>
                  active ? (
                    <div className="chart-tip">
                      <strong>{time(Number(label), true)}</strong>
                      {shown.map((s) => (
                        <div key={s.id}>
                          <i style={{ background: color(s.id) }} />
                          <b>
                            {format(
                              sampleAt(
                                s,
                                metric,
                                Number(label),
                                Math.max(10000, 2 * history.step_ms),
                              ),
                            )}
                          </b>
                          <span className="truncate">{s.name}</span>
                        </div>
                      ))}
                    </div>
                  ) : null
                }
              />
              {shown.flatMap((s) =>
                (s.restarts ?? []).map((t) => (
                  <ReferenceLine
                    key={s.id + t}
                    x={t}
                    stroke={color(s.id)}
                    strokeDasharray="3 3"
                  />
                )),
              )}
              {lines
                .filter((l) => !hidden.includes(l.id))
                .map((l) => (
                  <Line
                    key={l.key}
                    dataKey={l.key}
                    stroke={color(l.id)}
                    strokeWidth={2}
                    dot={false}
                    activeDot={{
                      r: 4,
                      stroke: "var(--surface)",
                      strokeWidth: 2,
                    }}
                    isAnimationActive={false}
                    connectNulls
                  />
                ))}
            </LineChart>
          </ResponsiveContainer>
        </div>
      ) : (
        <p className="chart-empty">No measurement in this range</p>
      )}
      <table className="chart-legend">
        <thead>
          <tr>
            <th scope="col">Series</th>
            <th scope="col">Latest</th>
            <th scope="col">Average</th>
            <th scope="col">Peak</th>
          </tr>
        </thead>
        <tbody>
          {series.map((s) => {
            const v = summary(s, metric);
            const on = !hidden.includes(s.id);
            return (
              <tr key={s.id} className={on ? "" : "off"}>
                <th scope="row">
                  <button
                    aria-pressed={on}
                    title={(on ? "Hide " : "Show ") + s.name}
                    onClick={() => toggle(s.id)}
                  >
                    <i style={{ background: color(s.id) }} />
                    <span className="truncate">{s.name}</span>
                  </button>
                </th>
                <td>{v ? format(v.latest) : missing}</td>
                <td>{v ? format(v.average) : missing}</td>
                <td>{v ? format(v.peak) : missing}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </section>
  );
}

export function RangeControls({
  range,
  choose,
  paused,
  pause,
}: {
  range: Range;
  choose: (r: Range) => void;
  paused: boolean;
  pause: (on: boolean) => void;
}) {
  return (
    <div className="sp-row">
      <div className="segmented" role="group" aria-label="Time range">
        {ranges.map((r) => (
          <button
            key={r}
            className="lower"
            aria-pressed={range === r}
            onClick={() => choose(r)}
          >
            {r}
          </button>
        ))}
      </div>
      <Button
        className="text-btn"
        variant="outline"
        size="sm"
        onClick={() => pause(!paused)}
      >
        {paused ? <Play /> : <Pause />}
        {paused ? "Resume" : "Pause"}
      </Button>
    </div>
  );
}

export function Charts({
  history,
  color,
  notes = {},
}: {
  history: History;
  color: (id: string) => string;
  notes?: Partial<Record<Metric, string>>;
}) {
  const [hidden, hide] = useState<string[]>([]);
  return (
    <div className="chart-grid">
      {metrics.map((m) => (
        <MetricChart
          key={m}
          metric={m}
          history={history}
          color={color}
          hidden={hidden}
          note={notes[m]}
          toggle={(id) =>
            hide(
              hidden.includes(id)
                ? hidden.filter((x) => x !== id)
                : [...hidden, id],
            )
          }
        />
      ))}
    </div>
  );
}
