import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { Box, Braces, Check, ChevronLeft, Coffee, Download, ExternalLink, Heart, Image, Info, type LucideIcon, Package, Search, SlidersHorizontal } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { api, qs, type CatalogSource, type ModrinthHit, type ModrinthProject, type ModrinthResults } from "../lib/api";
import { fetchVersions, sourceNames, versionsKey } from "../lib/catalog";
import { ago, compact } from "../lib/format";
import { keys, useMe } from "../lib/queries";
import { Link } from "react-router";
import { Button, Chip, cx, Input, Notice, Select, Spinner } from "./ui";

/**
 * In place of searching CurseForge on a panel with no key for it: where it
 * is turned on, or who can. Coming back to the page after adding the key,
 * as from another tab, finds it.
 */
export function CurseForgeOff() {
  const admin = useMe().data?.user.isAdmin;
  const qc = useQueryClient();
  useEffect(() => {
    const look = () => void qc.invalidateQueries({ queryKey: keys.meta });
    window.addEventListener("focus", look);
    return () => window.removeEventListener("focus", look);
  }, [qc]);
  return (
    <p className="rounded-md border border-dashed border-line-strong px-4 py-6 text-center text-[13px] text-muted" data-testid="curseforge-off">
      {admin ? (
        <>
          Add a CurseForge API key in{" "}
          <Link to="/settings" target="_blank" rel="noopener" className="font-medium text-accent hover:underline">
            Instance settings
          </Link>{" "}
          to search CurseForge.
        </>
      ) : (
        "The panel's administrator can turn on CurseForge."
      )}
    </p>
  );
}

export function useDebounced<T>(value: T, ms: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setDebounced(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return debounced;
}

const kindMarks: Record<string, LucideIcon> = { mod: Coffee, plugin: Coffee, datapack: Braces, resourcepack: Image, modpack: Package };

/** A hue for a name, the same each time: two of a kind told apart at a glance. */
function hueOf(name: string) {
  let h = 0;
  for (const c of name.toLowerCase()) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return [170, 210, 250, 290, 330, 30, 50, 130][h % 8];
}

/** A project's icon, or for one without, a mark of its kind tinted by its name. */
/** Where a project runs, where that is one side or needs both. */
function sideOf(hit: ModrinthHit) {
  if (hit.server_side === "unsupported") return "client only";
  if (hit.client_side === "unsupported") return "server only";
  return hit.client_side === "required" && hit.server_side === "required" ? "client and server" : null;
}

export function ProjectIcon({
  url,
  size = 36,
  kind,
  name = "",
  pixelated,
  initials,
}: { url?: string | null; size?: number; kind?: string; name?: string; pixelated?: boolean; initials?: boolean }) {
  const [broken, setBroken] = useState(false);
  useEffect(() => setBroken(false), [url]);
  const style = { width: size, height: size };
  if (url && !broken) {
    return (
      <img
        src={url}
        alt=""
        loading="lazy"
        onError={() => setBroken(true)}
        className="shrink-0 rounded-md bg-raised object-cover"
        style={{ ...style, imageRendering: pixelated ? "pixelated" : undefined }}
      />
    );
  }
  const Mark = kindMarks[kind ?? ""] ?? Box;
  const hue = hueOf(name || kind || "");
  return (
    <span
      data-mark={kind ?? "other"}
      className="grid shrink-0 place-items-center rounded-md"
      style={{ ...style, background: `hsl(${hue} var(--placeholder-bg))`, color: `hsl(${hue} var(--placeholder-fg))` }}
    >
      {initials && name ? (
        <span aria-hidden className="font-medium leading-none" style={{ fontSize: Math.round(size * 0.4) }}>
          {initialsOf(name)}
        </span>
      ) : (
        <Mark style={{ width: size / 2, height: size / 2 }} strokeWidth={1.75} />
      )}
    </span>
  );
}

/** Words in a file's name that say what it runs on, not what it is. */
const loaderWords = new Set(["fabric", "quilt", "forge", "neoforge", "mc"]);

/** "create-ponder-1.2" as "CP": the first letters of its first two words, loaders left out. */
function initialsOf(name: string) {
  const words = name.split(/[^\p{L}\p{N}]+/u).filter((w) => /^\p{L}/u.test(w) && !loaderWords.has(w.toLowerCase()));
  return ((words[0]?.[0] ?? name[0] ?? "") + (words[1]?.[0] ?? "")).toUpperCase();
}

type Kind = "mod" | "plugin" | "datapack" | "modpack" | "resourcepack";
type Order = "relevance" | "downloads" | "follows" | "newest" | "updated";

const orders: [Order, string][] = [
  ["relevance", "Relevance"],
  ["downloads", "Most downloaded"],
  ["follows", "Most followed"],
  ["updated", "Recently updated"],
  ["newest", "Newest"],
];

/** CurseForge has no followers to sort by, but how popular a project is. */
const ordersOf = (source: CatalogSource): [Order, string][] => (source === "curseforge" ? orders.map(([o, label]) => [o, o === "follows" ? "Popular" : label]) : orders);

/** A project whose author allows downloads of it only on CurseForge itself, which the panel cannot fetch. */
const handOnly = (hit: ModrinthHit) => hit.downloadable === false;

/** Its page, where it is from. */
const pageOf = (hit: ModrinthHit) => hit.page_url ?? `https://modrinth.com/${hit.project_type}/${hit.slug}`;

/** The furthest into a search's results a page may start. */
const lastOffset = 9_984;

/** "world-generation" as "World generation". */
const tagName = (tag: string) => (tag === "worldgen" ? "World generation" : tag.charAt(0).toUpperCase() + tag.slice(1).replace(/-/g, " "));

interface Props {
  /** Where to search: Modrinth unless said. */
  source?: CatalogSource;
  type: Kind;
  loader?: string;
  gameVersion?: string;
  /** What the results are narrowed to, in words: "Paper 1.21.4". */
  fits?: string;
  /** Project IDs and slugs already chosen, shown as such. */
  picked?: Set<string>;
  onPick: (hit: ModrinthHit) => void;
  /** Disables picking, while a previous pick is being saved. */
  busy?: boolean;
  placeholder?: string;
  /** What picking one is called, and having picked it: Add and Added. */
  pickLabels?: [string, string];
}

/**
 * Modrinth, narrowed to what fits the server: a search box, categories and
 * an order to browse by, and a closer look at any result before adding it.
 * It fills its parent and scrolls the filters and results inside it, under
 * a search box that stays put, so the parent must have a height.
 */
export function ModrinthSearch({ source = "modrinth", type, loader, gameVersion, fits, picked, onPick, busy, placeholder, pickLabels }: Props) {
  const [query, setQuery] = useState("");
  const q = useDebounced(query, 200);
  // With nothing typed there is nothing to be relevant to, so the most
  // downloaded come first until an order is chosen.
  const [order, setOrder] = useState<Order | null>(null);
  const sort = order ?? (q ? "relevance" : "downloads");
  const [filtering, setFiltering] = useState(false);
  const [chosen, setChosen] = useState<string[]>([]);
  // Where a mod is to run, as Modrinth's own Client and Server boxes ask.
  const [onServer, setOnServer] = useState(true);
  const [onClient, setOnClient] = useState(false);
  // CurseForge does not say where a mod runs.
  const sides = source === "modrinth";
  const side = !sides ? undefined : onServer ? (onClient ? "both" : undefined) : onClient ? "client" : "any";
  const [looking, setLooking] = useState<ModrinthHit | null>(null);

  const categories = useQuery({
    queryKey: [`${source}-categories`, type],
    queryFn: () => api.get<string[]>(`/catalog/${source}/categories?${qs({ type })}`),
    staleTime: 60 * 60_000,
  });
  const filters = { type, loader, gameVersion, q, sort, categories: chosen.join(",") || undefined, side };
  const results = useInfiniteQuery({
    queryKey: [source, filters],
    queryFn: ({ pageParam }) => api.get<ModrinthResults>(`/catalog/${source}/search?${qs({ ...filters, offset: pageParam || undefined })}`),
    initialPageParam: 0,
    getNextPageParam: (last) => {
      const next = last.offset + last.hits.length;
      // A search can be followed as far as its first ten thousand results.
      return last.hits.length > 0 && next < last.total_hits && next <= lastOffset ? next : undefined;
    },
    placeholderData: keepPreviousData,
    staleTime: 5 * 60_000,
  });
  const hits = results.data?.pages.flatMap((p) => p.hits) ?? [];
  const total = results.data?.pages[0]?.total_hits;

  // More are fetched as the end of the list comes into view. The filters
  // scroll with the results, so that however much room they take the
  // results can still be reached.
  const scroller = useRef<HTMLDivElement>(null);
  const shown = useRef<HTMLDivElement>(null);
  const end = useRef<HTMLLIElement>(null);
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } = results;
  useEffect(() => {
    // After a failure the next try is asked for by hand: the end of the list
    // is still in view, and would otherwise ask again without pause.
    if (!end.current || !hasNextPage || isFetchingNextPage || isFetchNextPageError) return;
    const seen = new IntersectionObserver((entries) => entries[0].isIntersecting && fetchNextPage(), { root: scroller.current, rootMargin: "200px" });
    seen.observe(end.current);
    return () => seen.disconnect();
  }, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage, hits.length]);
  // A different search starts from the top of its results, leaving the
  // filters where they are while the results are not scrolled to yet.
  const filterKey = JSON.stringify(filters);
  useEffect(() => {
    const box = scroller.current;
    const top = shown.current?.offsetTop ?? 0;
    if (box && box.scrollTop > top) box.scrollTop = top;
  }, [filterKey]);

  const isPicked = (hit: ModrinthHit) => !!(picked?.has(hit.project_id) || picked?.has(hit.slug));
  if (looking) {
    return (
      <ProjectDetail
        source={source}
        hit={looking}
        loader={loader}
        gameVersion={gameVersion}
        fits={fits}
        // Modrinth counts loaders among a project's categories; only its own are shown.
        tags={(looking.display_categories ?? []).filter((t) => categories.data?.includes(t))}
        picked={isPicked(looking)}
        has={(project) => !!(picked?.has(project.id) || picked?.has(project.slug))}
        busy={busy}
        pickLabels={pickLabels}
        onBack={() => setLooking(null)}
        onPick={() => onPick(looking)}
      />
    );
  }

  const narrowed = chosen.length + (side ? 1 : 0);
  return (
    <div className="flex h-full min-h-0 flex-col gap-2.5">
      <div className="flex gap-2">
        <div className="relative min-w-0 flex-1">
          <Search className="pointer-events-none absolute top-2 left-2.5 size-4 text-faint" />
          <Input autoFocus value={query} onChange={(e) => setQuery(e.target.value)} placeholder={placeholder ?? `Search ${sourceNames[source]}`} className="pl-8" />
          {results.isFetching && !results.isFetchingNextPage && <Spinner className="absolute top-2 right-2.5" />}
        </div>
        <Select aria-label="Sort by" value={sort} onChange={(e) => setOrder(e.target.value as Order)} className="w-44 shrink-0 max-sm:w-32">
          {ordersOf(source).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
        <Button icon={<SlidersHorizontal className="size-3.5" />} aria-expanded={filtering} onClick={() => setFiltering(!filtering)} className="shrink-0">
          <span className="max-sm:sr-only">Filters</span>
          {narrowed > 0 && <span className="text-accent">{narrowed}</span>}
        </Button>
      </div>
      <div ref={scroller} className="relative -mx-2 flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto overscroll-contain px-2">
        {filtering && (
          <div className="flex shrink-0 flex-col gap-2 rounded-md border border-line p-2.5">
            <div role="group" aria-label="Categories" className="flex flex-wrap gap-1.5">
              {categories.data?.map((c) => {
                const on = chosen.includes(c);
                return (
                  <button
                    key={c}
                    type="button"
                    aria-pressed={on}
                    onClick={() => setChosen(on ? chosen.filter((x) => x !== c) : [...chosen, c])}
                    className={cx("h-6 rounded-full border px-2.5 text-xs", on ? "border-accent bg-accent-wash text-fg" : "border-line-strong text-muted hover:bg-raised hover:text-fg")}
                  >
                    {tagName(c)}
                  </button>
                );
              })}
              {categories.isError && <span className="text-xs text-muted">The categories could not be loaded.</span>}
            </div>
            {type === "mod" && sides && (
              <fieldset className="flex flex-col gap-1 text-xs">
                <legend className="mb-1 font-medium">Runs on</legend>
                <div className="flex gap-4">
                  <label className="flex items-center gap-2">
                    <input type="checkbox" checked={onServer} onChange={(e) => setOnServer(e.target.checked)} className="size-3.5 accent-(--color-accent)" />
                    Server
                  </label>
                  <label className="flex items-center gap-2">
                    <input type="checkbox" checked={onClient} onChange={(e) => setOnClient(e.target.checked)} className="size-3.5 accent-(--color-accent)" />
                    Client
                  </label>
                </div>
                <span className="text-muted">Client mods run in each player's game, such as Sodium, and usually do nothing on a server.</span>
              </fieldset>
            )}
            {narrowed > 0 && (
              <button
                type="button"
                className="w-fit text-xs text-accent hover:underline"
                onClick={() => {
                  setChosen([]);
                  setOnServer(true);
                  setOnClient(false);
                }}
              >
                Clear filters
              </button>
            )}
          </div>
        )}
        <div ref={shown} className="flex flex-col gap-2.5">
          {total !== undefined && (
            <p className="text-xs text-faint" aria-live="polite">
              {total.toLocaleString()} {total === 1 ? "result" : "results"}
              {fits && ` for ${fits}`}
            </p>
          )}
          <ul className="-mx-2 flex flex-col">
            {hits.map((hit) => {
              const chosen = isPicked(hit);
              // One the panel cannot fetch is looked at, which says what to do instead.
              const byHand = handOnly(hit);
              return (
                <li key={hit.project_id} className="flex items-center gap-1">
                  <button
                    type="button"
                    disabled={chosen || busy}
                    onClick={() => (byHand ? setLooking(hit) : onPick(hit))}
                    className={cx("flex min-w-0 flex-1 items-center gap-3 rounded-md px-2 py-2 text-left", chosen ? "opacity-60" : "hover:bg-raised")}
                  >
                    <ProjectIcon url={hit.icon_url} kind={hit.project_type} name={hit.title} />
                    <span className="min-w-0 flex-1">
                      <span className="flex items-baseline gap-2">
                        <span className="truncate text-[13px] font-medium">{hit.title}</span>
                        <span className="shrink-0 text-xs text-faint">by {hit.author}</span>
                        {sideOf(hit) && <Chip>{sideOf(hit)}</Chip>}
                        {byHand && <Chip className="border-warn/40 text-warn">upload by hand</Chip>}
                      </span>
                      <span className="block truncate text-xs text-muted">{hit.description}</span>
                    </span>
                    {chosen ? (
                      <Check className="size-4 shrink-0 text-accent" />
                    ) : (
                      <span className="flex shrink-0 items-center gap-1 font-mono text-[11px] text-faint">
                        <Download className="size-3" />
                        {compact.format(hit.downloads)}
                      </span>
                    )}
                  </button>
                  <Button size="sm" variant="ghost" icon={<Info className="size-4" />} aria-label={`About ${hit.title}`} title="About this" onClick={() => setLooking(hit)} className="mr-1 shrink-0" />
                </li>
              );
            })}
            {results.data && hits.length === 0 && (
              <li className="px-2 py-8 text-center text-[13px] text-muted">
                Nothing on {sourceNames[source]} matches that{fits ? ` for ${fits}` : " for this server"}.
              </li>
            )}
            {results.isError && !isFetchNextPageError && <li className="px-2 py-8 text-center text-[13px] text-danger">{results.error.message}</li>}
            {hasNextPage &&
              (isFetchNextPageError ? (
                <li className="flex items-center justify-center gap-3 py-3 text-xs text-muted">
                  Could not load more.
                  <Button size="sm" onClick={() => fetchNextPage()}>
                    Try again
                  </Button>
                </li>
              ) : (
                <li ref={end} className="flex justify-center py-3">
                  <Spinner />
                </li>
              ))}
          </ul>
        </div>
      </div>
    </div>
  );
}

interface DetailProps {
  source: CatalogSource;
  hit: ModrinthHit;
  loader?: string;
  gameVersion?: string;
  fits?: string;
  tags: string[];
  picked: boolean;
  /** Whether a project it needs is already chosen. */
  has: (project: ModrinthProject) => boolean;
  busy?: boolean;
  onBack: () => void;
  onPick: () => void;
  pickLabels?: [string, string];
}

/** One result looked at closely: what it is, which versions fit, and what it needs. */
function ProjectDetail({ source, hit, loader, gameVersion, fits, tags, picked, has, busy, onBack, onPick, pickLabels = ["Add", "Added"] }: DetailProps) {
  const versions = useQuery({
    queryKey: versionsKey(source, hit.project_id, { loader, gameVersion }),
    queryFn: () => fetchVersions(source, hit.project_id, { loader, gameVersion }),
    staleTime: 5 * 60_000,
  });
  // What its newest version for this server needs beside it. The panel
  // installs that one unless it needs a newer Java than the server has.
  const newest = versions.data?.find((v) => v.version_type === "release") ?? versions.data?.[0];
  const required = (newest?.dependencies ?? []).filter((d) => d.dependency_type === "required");
  const needed = [...new Set(required.filter((d) => d.project_id).map((d) => d.project_id as string))];
  // Some are given as a version of a project and not the project, and are not looked up by name.
  const unnamed = required.filter((d) => !d.project_id).length;
  // The panel cannot fetch it: it is downloaded from its page and uploaded.
  const byHand = handOnly(hit) || newest?.downloadable === false;
  const name = sourceNames[source];
  const needs = useQuery({
    queryKey: [`${source}-projects`, needed],
    queryFn: () => api.get<ModrinthProject[]>(`/catalog/${source}/projects?${qs({ ids: needed.join(",") })}`),
    enabled: needed.length > 0,
    staleTime: 5 * 60_000,
  });
  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      <button type="button" onClick={onBack} className="flex w-fit items-center gap-1 text-xs text-muted hover:text-fg">
        <ChevronLeft className="size-3.5" />
        Results
      </button>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain pr-1">
        <div className="flex items-start gap-3">
          <ProjectIcon url={hit.icon_url} size={56} kind={hit.project_type} name={hit.title} />
          <div className="min-w-0 flex-1">
            <p className="text-[15px] font-semibold">{hit.title}</p>
            <p className="text-xs text-faint">by {hit.author}</p>
            <p className="mt-1.5 text-[13px] leading-relaxed text-muted">{hit.description}</p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted">
          <span className="flex items-center gap-1">
            <Download className="size-3.5" />
            {compact.format(hit.downloads)} downloads
          </span>
          {hit.follows !== undefined && (
            <span className="flex items-center gap-1">
              <Heart className="size-3.5" />
              {compact.format(hit.follows)} followers
            </span>
          )}
          {hit.date_modified && <span>Updated {ago(hit.date_modified)}</span>}
          {hit.license && <span>Licence {hit.license}</span>}
        </div>
        {tags.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {tags.map((t) => (
              <Chip key={t}>{tagName(t)}</Chip>
            ))}
          </div>
        )}
        <section className="flex flex-col gap-1.5">
          <h3 className="text-[13px] font-medium">Versions{fits ? ` for ${fits}` : ""}</h3>
          {versions.isPending ? (
            <Spinner />
          ) : versions.isError ? (
            <p className="text-xs text-danger">{versions.error.message}</p>
          ) : versions.data.length === 0 ? (
            <p className="text-xs text-muted">None fit this server, so it cannot be added.</p>
          ) : (
            <ul className="flex flex-col text-xs">
              {versions.data.slice(0, 5).map((v) => (
                <li key={v.id} className="flex items-baseline gap-2 py-0.5">
                  <span className="truncate font-mono">{v.version_number}</span>
                  {v.version_type !== "release" && <span className="shrink-0 text-warn">{v.version_type}</span>}
                  <span className="ml-auto shrink-0 text-faint">{ago(v.date_published)}</span>
                </li>
              ))}
              {versions.data.length > 5 && <li className="py-0.5 text-faint">and {versions.data.length - 5} older</li>}
            </ul>
          )}
        </section>
        {needed.length + unnamed > 0 && (
          <section className="flex flex-col gap-1.5">
            <h3 className="text-[13px] font-medium">Needs</h3>
            <p className="text-xs text-muted">What the newest version{fits ? ` for ${fits}` : ""} needs to work. These are not added for you.</p>
            <ul className="flex flex-col gap-1.5">
              {needs.data?.map((p) => (
                <li key={p.id} className="flex items-center gap-2 text-[13px]">
                  <ProjectIcon url={p.icon_url} size={20} kind={p.project_type} name={p.title} />
                  {p.title}
                  {has(p) && (
                    <span className="flex items-center gap-1 text-xs text-muted">
                      <Check className="size-3.5 text-accent" />
                      added
                    </span>
                  )}
                </li>
              ))}
              {needed.length > 0 && needs.isPending && <Spinner />}
              {unnamed > 0 && (
                <li className="text-xs text-muted">
                  {needed.length > 0 ? "And " : ""}
                  {unnamed === 1 ? "one other project" : `${unnamed} other projects`}, named on the project's {name} page.
                </li>
              )}
              {needs.isError && (
                <li className="text-xs text-muted">
                  {needed.length === 1 ? "One other project" : `${needed.length} other projects`}, named on the project's {name} page.
                </li>
              )}
            </ul>
          </section>
        )}
      </div>
      {byHand && !picked && (
        <Notice>
          {hit.project_type === "modpack"
            ? `Its author only allows downloads on ${name}, so it cannot be installed from here.`
            : `Its author only allows downloads on ${name}. Download it there, then add it with Upload.`}
        </Notice>
      )}
      <div className="flex items-center justify-between gap-3 border-t border-line pt-3">
        <a href={pageOf(hit)} target="_blank" rel="noreferrer" className="flex items-center gap-1 text-xs text-accent hover:underline">
          Open on {name}
          <ExternalLink className="size-3" />
        </a>
        {byHand && !picked ? (
          <a href={pageOf(hit)} target="_blank" rel="noreferrer" className="flex items-center gap-1.5 text-[13px] font-medium text-accent hover:underline">
            Download on {name}
            <ExternalLink className="size-3.5" />
          </a>
        ) : picked ? (
          <span className="flex items-center gap-1.5 text-[13px] text-muted">
            <Check className="size-4 text-accent" />
            {pickLabels[1]}
          </span>
        ) : (
          <Button variant="primary" loading={busy} disabled={versions.data?.length === 0} onClick={onPick}>
            {pickLabels[0]}
          </Button>
        )}
      </div>
    </div>
  );
}
