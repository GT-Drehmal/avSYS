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
  /** avSYS's servers' part of it, drawn bright over the rest, where known. */
  part?: number;
  title: string;
  to?: string;
}

const percent = (n: number) => `${Math.min(100, Math.max(0, n * 100))}%`;

function Bar({ label, text, share, part, title, to }: BarProps) {
  const tone = share === undefined ? undefined : level(share);
  // The bright colour: the accent, or amber or red as it fills. The rest of
  // what is in use is the same, dimmed towards the track (app.css).
  const colour = tone === "full" ? "var(--color-danger)" : tone === "high" ? "var(--color-warn)" : "var(--color-accent)";
  const twoTone = share !== undefined && part !== undefined;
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
          className="relative mt-1 block h-1.5 overflow-hidden rounded-full bg-raised"
        >
          <span
            data-segment="used"
            className="absolute inset-y-0 left-0 rounded-full"
            style={{
              width: percent(share),
              background: twoTone ? `color-mix(in srgb, ${colour} var(--usage-dim), var(--color-raised))` : colour,
            }}
          />
          {twoTone && (
            <span
              data-segment="servers"
              className="absolute inset-y-0 left-0 rounded-full"
              // A line of the track's colour between the two parts.
              style={{ width: percent(Math.min(part, share)), background: colour, boxShadow: "1px 0 0 var(--color-raised)" }}
            />
          )}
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
 * How much of the cluster is taken, at the foot of the sidebar: what the
 * nodes use of memory, CPU and disk, with avSYS's servers' part of it bright
 * where it is known, and in each title.
 * Not shown where the cluster does not say, nor on a phone, where the
 * sidebar is a bar along the top. Storage alone is left out where the nodes'
 * disks are not known.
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
  if (!u?.available || !u.memory || !u.cpu) return null;
  const { memory, cpu, storage } = u;
  const to = admin ? "/nodes" : undefined;
  const share = (used: number, total?: number) => (total ? used / total : undefined);
  const cores = (milli: number) => (milli % 1000 === 0 ? String(milli / 1000) : figure(milli / 1000));
  return (
    <section aria-label="Cluster usage" className="hidden flex-col gap-0.5 md:order-first md:mb-1 md:flex">
      <Bar
        label="Memory"
        text={sizes(memory.used, memory.total)}
        share={share(memory.used, memory.total)}
        part={memory.servers === undefined ? undefined : share(memory.servers, memory.total)}
        title={`In use: ${size(memory.used)} of ${size(memory.total)}. ${
          memory.servers === undefined
            ? `Given to servers: ${size(memory.given)}.`
            : `avSYS servers: ${size(memory.servers)} (given ${size(memory.given)}).`
        }`}
        to={to}
      />
      <Bar
        label="CPU"
        text={`${figure(cpu.used / 1000)} / ${cores(cpu.total)} cores`}
        share={share(cpu.used, cpu.total)}
        part={cpu.servers === undefined ? undefined : share(cpu.servers, cpu.total)}
        title={`In use: ${figure(cpu.used / 1000)} of ${cores(cpu.total)} cores.${
          cpu.servers === undefined ? "" : ` avSYS servers: ${figure(cpu.servers / 1000)} cores.`
        }`}
        to={to}
      />
      {storage?.disk !== undefined && storage.total ? (
        <Bar
          label="Storage"
          text={sizes(storage.disk, storage.total)}
          share={share(storage.disk, storage.total)}
          // Sizes given, which may be more than the disks hold of them.
          part={share(Math.min(storage.used, storage.disk), storage.total)}
          title={`In use: ${size(storage.disk)} of ${size(storage.total)}. Given to avSYS servers: ${size(storage.servers)}. Snapshots: ${size(storage.snapshots)}.`}
          to={to}
        />
      ) : null}
    </section>
  );
}
