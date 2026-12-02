import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, type UsageSummary } from "../lib/api";
import { cx } from "./ui";

const GiB = 1024 ** 3;
const TiB = 1024 ** 4;

/** A figure with one decimal under ten, and whole above. */
const figure = (n: number) => (n >= 10 ? String(Math.round(n)) : n.toFixed(1));

/** Two sizes in the unit the larger fills: "14 / 64 GB", "2.1 / 3.6 TB". */
function sizes(used: number, total: number) {
  const [unit, name] = total >= TiB ? [TiB, "TB"] : [GiB, "GB"];
  return `${figure(used / unit)} / ${figure(total / unit)} ${name}`;
}

/** One size, in the unit it fills. */
const size = (n: number) => (n >= TiB ? `${figure(n / TiB)} TB` : `${figure(n / GiB)} GB`);

/** Normal, high from 80%, full from 95%. */
const level = (share: number) => (share >= 0.95 ? "full" : share >= 0.8 ? "high" : "normal");

interface BarProps {
  label: string;
  text: string;
  /** Where nothing is known to measure it against, no bar is drawn. */
  share?: number;
  title: string;
  to?: string;
}

function Bar({ label, text, share, title, to }: BarProps) {
  const tone = share === undefined ? undefined : level(share);
  const body = (
    <>
      <span className="flex items-baseline justify-between gap-2 text-[11px] leading-tight">
        <span className="text-muted">{label}</span>
        <span className="truncate font-mono text-faint tabular-nums">{text}</span>
      </span>
      {share !== undefined && (
        <span
          role="meter"
          aria-label={label}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(share * 100)}
          aria-valuetext={text}
          data-level={tone}
          className="mt-1 block h-1 overflow-hidden rounded-full bg-raised"
        >
          <span
            className={cx("block h-full rounded-full", tone === "full" ? "bg-danger" : tone === "high" ? "bg-warn" : "bg-accent")}
            style={{ width: `${Math.min(100, share * 100)}%` }}
          />
        </span>
      )}
    </>
  );
  const className = "block rounded-md px-2.5 py-1";
  return to ? (
    <Link to={to} title={title} data-testid="usage-bar" className={cx(className, "hover:bg-raised/60")}>
      {body}
    </Link>
  ) : (
    <div title={title} data-testid="usage-bar" className={className}>
      {body}
    </div>
  );
}

/**
 * How much of the cluster is taken, at the foot of the sidebar: memory given
 * to servers that run, CPU in use, and storage. Not shown where the cluster
 * does not say, nor on a phone, where the sidebar is a bar along the top.
 */
export function UsageBars({ admin }: { admin: boolean }) {
  const summary = useQuery({
    queryKey: ["usage-summary"],
    queryFn: () => api.get<UsageSummary>("/usage"),
    // Only while the tab is seen: polling stops while it is hidden.
    refetchInterval: 30_000,
    retry: false,
  });
  const u = summary.data;
  if (!u?.available || !u.memory || !u.cpu || !u.storage) return null;
  const { memory, cpu, storage } = u;
  const to = admin ? "/nodes" : undefined;
  const share = (used: number, total?: number) => (total ? used / total : undefined);
  const cores = (milli: number) => (milli % 1000 === 0 ? String(milli / 1000) : figure(milli / 1000));
  return (
    <section aria-label="Cluster usage" className="hidden flex-col gap-0.5 md:order-first md:mb-1 md:flex">
      <Bar
        label="Memory"
        text={sizes(memory.given, memory.total)}
        share={share(memory.given, memory.total)}
        title={`Given to servers: ${size(memory.given)}. In use: ${size(memory.used)}. In all: ${size(memory.total)}.`}
        to={to}
      />
      <Bar
        label="CPU"
        text={`${figure(cpu.used / 1000)} / ${cores(cpu.total)} cores`}
        share={share(cpu.used, cpu.total)}
        title={`In use: ${figure(cpu.used / 1000)} of ${cores(cpu.total)} cores.`}
        to={to}
      />
      <Bar
        label="Storage"
        text={storage.total ? sizes(storage.used, storage.total) : size(storage.used)}
        share={share(storage.used, storage.total)}
        title={`Servers: ${size(storage.servers)}. Snapshots: ${size(storage.snapshots)}.${storage.total ? ` In all: ${size(storage.total)}.` : ""}`}
        to={to}
      />
    </section>
  );
}
