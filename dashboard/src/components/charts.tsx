"use client";

import {
  Bar, BarChart, CartesianGrid, Legend, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis,
} from "recharts";

type Point = { label: string; value: number };

const axis = { stroke: "var(--border)", tick: { fill: "var(--muted)", fontSize: 11 }, tickLine: false };
const tooltip = {
  contentStyle: { background: "var(--card)", border: "1px solid var(--border)", borderRadius: 6, fontSize: 12 },
  labelStyle: { color: "var(--foreground)", fontWeight: 500 },
  itemStyle: { color: "var(--foreground)" },
  cursor: { fill: "var(--border)", opacity: 0.4 },
};

const Empty = () => <div className="grid h-full place-items-center text-sm text-muted">No data yet</div>;

/** Single-series horizontal bars (categories → counts). One hue: title names the series, no legend. */
export function HBar({ data, height = 220 }: { data: Point[]; height?: number }) {
  if (!data.some((d) => d.value > 0)) return <div style={{ height }}><Empty /></div>;
  const rows = data.map((d) => ({ ...d, label: d.label.replaceAll("_", " ") }));
  return (
    <ResponsiveContainer width="100%" height={height}>
      <BarChart data={rows} layout="vertical" margin={{ left: 8, right: 24, top: 4, bottom: 4 }} barCategoryGap={4}>
        <CartesianGrid horizontal={false} stroke="var(--border)" strokeDasharray="2 4" />
        <XAxis type="number" allowDecimals={false} {...axis} />
        <YAxis type="category" dataKey="label" width={130} {...axis} axisLine={false} />
        <Tooltip {...tooltip} />
        <Bar isAnimationActive={false} dataKey="value" name="Count" fill="var(--series-1)" radius={[0, 4, 4, 0]} maxBarSize={18}
          label={{ position: "right", fill: "var(--muted)", fontSize: 11 }} />
      </BarChart>
    </ResponsiveContainer>
  );
}

/** Score distribution: 10 bins, single sequential hue. */
export function Histogram({ data, height = 220 }: { data: Point[]; height?: number }) {
  if (!data.some((d) => d.value > 0)) return <div style={{ height }}><Empty /></div>;
  return (
    <ResponsiveContainer width="100%" height={height}>
      <BarChart data={data} margin={{ left: -16, right: 8, top: 8, bottom: 0 }} barCategoryGap={2}>
        <CartesianGrid vertical={false} stroke="var(--border)" strokeDasharray="2 4" />
        <XAxis dataKey="label" {...axis} interval={0} fontSize={10} />
        <YAxis allowDecimals={false} {...axis} axisLine={false} />
        <Tooltip {...tooltip} />
        <Bar isAnimationActive={false} dataKey="value" name="Opportunities" fill="var(--series-1)" radius={[4, 4, 0, 0]} />
      </BarChart>
    </ResponsiveContainer>
  );
}

const SERIES = [
  { key: "companies", name: "Companies", color: "var(--series-1)" },
  { key: "publications", name: "Publications", color: "var(--series-2)" },
  { key: "signals", name: "Signals", color: "var(--series-3)" },
] as const;

/** Weekly discovery trend, three series on one axis (all counts). Legend + table view for accessibility. */
export function Trend({ data, height = 240 }: { data: Record<string, string | number>[]; height?: number }) {
  return (
    <div>
      <ResponsiveContainer width="100%" height={height}>
        <LineChart data={data} margin={{ left: -16, right: 12, top: 8, bottom: 0 }}>
          <CartesianGrid vertical={false} stroke="var(--border)" strokeDasharray="2 4" />
          <XAxis dataKey="label" {...axis} />
          <YAxis allowDecimals={false} {...axis} axisLine={false} />
          <Tooltip {...tooltip} cursor={{ stroke: "var(--muted)", strokeWidth: 1 }} />
          <Legend iconType="plainline" wrapperStyle={{ fontSize: 12, color: "var(--muted)" }} />
          {SERIES.map((s) => (
            <Line isAnimationActive={false} key={s.key} dataKey={s.key} name={s.name} stroke={s.color} strokeWidth={2}
              dot={false} activeDot={{ r: 4, stroke: "var(--card)", strokeWidth: 2 }} />
          ))}
        </LineChart>
      </ResponsiveContainer>
      <details className="mt-2 text-xs">
        <summary className="cursor-pointer text-muted">Table view</summary>
        <div className="mt-2 overflow-x-auto">
          <table className="w-full tabular-nums">
            <thead><tr><th className="th">Week</th>{SERIES.map((s) => <th key={s.key} className="th">{s.name}</th>)}</tr></thead>
            <tbody>{data.map((r) => (
              <tr key={String(r.label)}><td className="td">{r.label}</td>{SERIES.map((s) => <td key={s.key} className="td">{r[s.key]}</td>)}</tr>
            ))}</tbody>
          </table>
        </div>
      </details>
    </div>
  );
}
