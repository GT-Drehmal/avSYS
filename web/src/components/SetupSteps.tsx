import { Link } from "react-router";
import { useOrg } from "./Shell";
import { Button, buttonClass } from "./ui";
import { useMe } from "../lib/queries";
import { setSetupHidden, useSetupHidden, useSetupSteps } from "../lib/setupsteps";

/** The setup steps someone has left in this organization, at the top of its servers. */
export function SetupSteps() {
  const membership = useOrg();
  const org = membership?.slug ?? "";
  const user = useMe().data?.user.id;
  const hidden = useSetupHidden(user, org);
  const steps = useSetupSteps(org, membership?.role, !hidden);
  if (hidden || !user || steps.length === 0) return null;
  return (
    <section aria-label="Finish setting up" className="mb-6 rounded-lg border border-line bg-surface">
      <header className="flex items-center gap-3 border-b border-line px-4 py-2.5">
        <h2 className="text-[13px] font-semibold">Finish setting up</h2>
        <span className="text-xs text-muted">{steps.length} left</span>
        <span className="flex-1" />
        <Button size="sm" variant="ghost" onClick={() => setSetupHidden(user, org, true)}>
          Hide
        </Button>
      </header>
      {/* Not a list to the page: the servers are the page's list. */}
      <div>
        {steps.map((s) => (
          <div key={s.key} data-step={s.key} className="flex items-center gap-3 border-b border-line px-4 py-2 last:border-b-0">
            <span className="min-w-0 flex-1 text-[13px]">{s.text}</span>
            <Link to={s.to} className={buttonClass("default", "sm", true)}>
              {s.action}
            </Link>
          </div>
        ))}
      </div>
    </section>
  );
}
