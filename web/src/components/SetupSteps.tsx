import { Check, ChevronDown } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import { useOrg } from "./Shell";
import { Button, cx } from "./ui";
import { useMe } from "../lib/queries";
import { setSetupFolded, setSetupHidden, useSetupFolded, useSetupHidden, useSetupSteps } from "../lib/setupsteps";

/** The setup steps of someone in this organization, ticked as they are done, at the top of its servers. */
export function SetupSteps() {
  const membership = useOrg();
  const org = membership?.slug ?? "";
  const user = useMe().data?.user.id;
  const hidden = useSetupHidden(user, org);
  const folded = useSetupFolded(user, org);
  // This visit: one on which everything was done says so, and the next has none of it.
  const [visit] = useState(() => Math.random().toString(36).slice(2));
  const { steps, finished, seen } = useSetupSteps(org, membership?.role, !hidden, visit);
  if (hidden || finished || !user || steps.length === 0) return null;
  const done = steps.filter((s) => s.done).length;
  const allSet = done === steps.length;
  if (allSet && !seen) return null;
  const open = !folded && !allSet;
  return (
    <section aria-label="Finish setting up" className="mb-6 overflow-hidden rounded-lg border border-line bg-surface">
      <div className={cx("flex h-10 items-center gap-2 pr-2", open && "border-b border-line")}>
        <button
          type="button"
          aria-expanded={allSet ? undefined : open}
          disabled={allSet}
          onClick={() => setSetupFolded(user, org, !folded)}
          className="flex h-full min-w-0 flex-1 items-center gap-3 pl-4 text-left enabled:hover:bg-raised/60"
        >
          {!allSet && <ChevronDown className={cx("size-3.5 shrink-0 text-faint transition-transform", !open && "-rotate-90")} />}
          <span className="truncate text-[13px] font-semibold">Finish setting up</span>
          <span aria-hidden className="h-1 w-16 shrink-0 overflow-hidden rounded-full bg-line">
            <span className="block h-full rounded-full bg-accent" style={{ width: `${(done / steps.length) * 100}%` }} />
          </span>
          <span className="shrink-0 text-xs whitespace-nowrap text-muted">{allSet ? "All set" : `${done} of ${steps.length}`}</span>
        </button>
        <Button size="sm" variant="ghost" onClick={() => setSetupHidden(user, org, true)}>
          Hide
        </Button>
      </div>
      {open && (
        // Not a list to the page: the servers are the page's list.
        <div className="py-1">
          {steps.map((s) => (
            <div key={s.key} data-step={s.key} data-done={s.done ? "" : undefined} className="flex h-8 items-center gap-2.5 px-4">
              {s.done ? (
                <span className="flex size-4 shrink-0 items-center justify-center rounded-full bg-accent/20 text-accent">
                  <Check className="size-3" strokeWidth={3} />
                </span>
              ) : (
                <span className="size-4 shrink-0 rounded-full border-[1.5px] border-line-strong" />
              )}
              <span className={cx("min-w-0 flex-1 truncate text-[13px]", s.done && "text-faint line-through")}>
                {s.text}
                {s.done && <span className="sr-only"> (done)</span>}
              </span>
              {!s.done && (
                <Link
                  to={s.to}
                  className="inline-flex h-6 shrink-0 items-center rounded-md border border-line-strong bg-raised px-2 text-xs font-medium whitespace-nowrap text-fg transition-colors hover:bg-hover"
                >
                  {s.action}
                </Link>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
