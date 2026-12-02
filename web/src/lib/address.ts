import type { Server } from "./api";

/**
 * Where players join it. Behind the shared address that is its hostname,
 * which the router answers to as soon as it is saved: shown at once, with
 * the router's port if it has one, and not only once the server's status
 * catches up.
 */
export function addressOf(server: Server): string {
  const { status, spec } = server;
  const host = spec.expose.hostname;
  if (spec.expose.type !== "Router" || !host) return status.address ?? "";
  const port = /:(\d+)$/.exec(status.address ?? "")?.[1];
  return port ? `${host}:${port}` : host;
}

/** Splits a hostname into the name before one of the organization's domains, and that domain. */
export function splitHost(host: string, domains: string[]): { part: string; domain: string } {
  const lower = host.toLowerCase();
  const domain = [...domains].sort((a, b) => b.length - a.length).find((d) => lower.endsWith(`.${d}`));
  if (domain) return { part: host.slice(0, -(domain.length + 1)), domain };
  return host || domains.length === 0 ? { part: host, domain: "" } : { part: "", domain: domains[0] };
}

/**
 * The hostname a name and a domain make. A whole name typed or pasted in is
 * taken as it is: one under the organization's domains, or one ending in a
 * dot, which says it is whole.
 */
export function joinHost(part: string, domain: string, domains: string[]): string {
  const typed = part.trim();
  const p = typed.replace(/\.$/, "");
  const lower = p.toLowerCase();
  if (!domain || !p || typed.endsWith(".") || domains.some((d) => lower === d || lower.endsWith(`.${d}`))) return p;
  return `${p}.${domain}`;
}
