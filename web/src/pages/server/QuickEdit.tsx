import { Pencil } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Button, Checked, CopyText, Input, Select } from "../../components/ui";
import { addressOf, joinHost, splitHost } from "../../lib/address";
import { api, type Server } from "../../lib/api";
import { quantity } from "../../lib/format";
import { useUpdateServer } from "../../lib/queries";
import { fromGigabytes, toGigabytes } from "../../lib/software";
import { toast } from "../../lib/toast";

// The address and memory in a server's header, which admins can change
// there: a pencil beside each opens a small form in its place. It saves
// through the same change of settings as Settings does, which checks it
// the same way.

/**
 * A value and its buttons are one: pointed at anywhere, or with keyboard
 * focus on any of its buttons, all of its buttons show, and none once left.
 */
const value = "group/value flex min-w-0 items-center gap-1";
const shown = "group-hover/value:opacity-100 group-has-[:focus-visible]/value:opacity-100";

/** The pencil that opens a value's form: shown with its value's other buttons, and always on a touch screen. */
function EditButton({ label, onClick, buttonRef }: { label: string; onClick: () => void; buttonRef: React.Ref<HTMLButtonElement> }) {
  return (
    <button
      ref={buttonRef}
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      className={`inline-flex size-6 shrink-0 items-center justify-center rounded-sm text-faint opacity-0 transition-opacity hover:text-fg pointer-coarse:opacity-100 ${shown}`}
    >
      <Pencil className="size-3.5" />
    </button>
  );
}

/**
 * A value's small form: Enter or Save saves, Esc or Cancel leaves it as it
 * was. Each says whether it was finished with the keyboard, which then goes
 * back to the pencil; finished with the mouse, nothing keeps the focus.
 */
function InlineForm({ onSave, onCancel, saving, error, missing, children }: { onSave: (keyboard: boolean) => void; onCancel: (keyboard: boolean) => void; saving: boolean; error: string; missing?: string; children: ReactNode }) {
  // Whether it was last used with the keyboard rather than a pointer.
  const keyboard = useRef(true);
  return (
    <form
      className="flex flex-col gap-1"
      onPointerDown={() => {
        keyboard.current = false;
      }}
      onSubmit={(e) => {
        e.preventDefault();
        e.stopPropagation();
        onSave(keyboard.current);
      }}
      onKeyDown={(e) => {
        keyboard.current = true;
        if (e.key !== "Escape") return;
        e.preventDefault();
        e.stopPropagation();
        onCancel(true);
      }}
    >
      <Checked missing={missing}>
        <div className="flex flex-wrap items-center gap-1.5">
          {children}
          <div className="flex gap-1.5">
            <Button type="submit" size="sm" variant="primary" loading={saving}>
              Save
            </Button>
            <Button size="sm" variant="ghost" onClick={() => onCancel(keyboard.current)}>
              Cancel
            </Button>
          </div>
        </div>
      </Checked>
      {error && (
        <p role="alert" className="text-xs leading-relaxed text-danger">
          {error}
        </p>
      )}
    </form>
  );
}

interface EditProps {
  server: Server;
  /** Whether the viewer may change it: Admin and up. */
  canEdit: boolean;
  editing: boolean;
  onEditing: (on: boolean) => void;
}

/**
 * Focus goes back to the pencil once its form is finished with the keyboard,
 * so the keyboard is where it was: unless it went on elsewhere, as to the
 * other value's form. Finished with the mouse, it is left with nothing, and
 * the pencil goes once the mouse does.
 */
function useReturnFocus(editing: boolean) {
  const pencil = useRef<HTMLButtonElement>(null);
  const was = useRef(editing);
  const back = useRef(false);
  useEffect(() => {
    const lost = !document.activeElement || document.activeElement === document.body;
    // Shown as keyboard focus where the browser takes the hint.
    if (was.current && !editing && back.current && lost) pencil.current?.focus({ focusVisible: true } as FocusOptions);
    if (!editing) back.current = false;
    was.current = editing;
  }, [editing]);
  /** Says the form was finished, and whether with the keyboard. */
  const finished = (keyboard: boolean) => {
    back.current = keyboard;
  };
  return { pencil, finished };
}

export function AddressValue({ server, canEdit, editing, onEditing }: EditProps) {
  const address = addressOf(server);
  // A server with no network has no address to give it: Settings says so.
  const editable = canEdit && server.spec.expose.type !== "None";
  const { pencil, finished } = useReturnFocus(editing);
  // Known before the form opens, so that it opens with them.
  const domains = useDomains(server.org, editable);
  if (editable && editing) {
    if (domains.isPending) return <span className="text-muted">…</span>;
    return (
      <AddressFields
        server={server}
        domains={domains.data?.domains ?? []}
        onClose={(keyboard) => {
          finished(keyboard);
          onEditing(false);
        }}
      />
    );
  }
  if (!address) {
    return editable ? (
      <button ref={pencil} type="button" onClick={() => onEditing(true)} className="text-accent hover:underline">
        Set address
      </button>
    ) : (
      <span className="text-muted">Not set</span>
    );
  }
  return (
    <span className={value}>
      <CopyText value={address} className="min-w-0" iconClassName={shown} />
      {editable && <EditButton label="Edit address" onClick={() => onEditing(true)} buttonRef={pencil} />}
    </span>
  );
}

/** The organization's domains, as the new-server form and its settings ask for them. */
const useDomains = (org: string, enabled: boolean) =>
  useQuery({ queryKey: ["domains", org], queryFn: () => api.get<{ domains: string[] }>(`/orgs/${org}/domains`), enabled });

function AddressFields({ server, domains, onClose }: { server: Server; domains: string[]; onClose: (keyboard: boolean) => void }) {
  const was = server.spec.expose.hostname ?? "";
  const [start] = useState(() => splitHost(was, domains));
  const [part, setPart] = useState(start.part);
  const [domain, setDomain] = useState(start.domain);
  const [error, setError] = useState("");
  const update = useUpdateServer(server.org, server.name, { quiet: true });
  const save = (keyboard: boolean) => {
    const hostname = joinHost(part, domain, domains);
    if (hostname === was) return onClose(keyboard);
    setError("");
    update.mutate(
      { spec: { expose: { ...server.spec.expose, hostname } } },
      {
        onSuccess: () => {
          toast.info("Address saved");
          onClose(keyboard);
        },
        onError: (err) => setError(err instanceof Error ? err.message : "Something went wrong."),
      },
    );
  };
  return (
    // Behind the shared address it is how players reach it, so it has to be said, as in Settings.
    <InlineForm onSave={save} onCancel={onClose} saving={update.isPending} error={error} missing="Enter an address.">
      <div className="flex min-w-0 flex-1 basis-48 items-center gap-1.5">
        <Input
          aria-label="Address"
          autoFocus
          onFocus={(e) => e.currentTarget.select()}
          required={server.spec.expose.type === "Router"}
          value={part}
          onChange={(e) => {
            setPart(e.target.value);
            setError("");
          }}
          placeholder={domain ? "name" : "play.example.com"}
          className="min-w-0 flex-1 font-mono"
          spellCheck={false}
          autoCapitalize="off"
          autoCorrect="off"
        />
        {domains.length > 0 && (
          <Select aria-label="Domain" value={domain} onChange={(e) => setDomain(e.target.value)} className="w-auto max-w-32 shrink-0 font-mono">
            {domains.map((d) => (
              <option key={d} value={d}>
                .{d}
              </option>
            ))}
            <option value="">Other</option>
          </Select>
        )}
      </div>
    </InlineForm>
  );
}

export function MemoryValue({ server, canEdit, editing, onEditing, onRestartDue }: EditProps & { onRestartDue: (generation: number) => void }) {
  const { pencil, finished } = useReturnFocus(editing);
  if (canEdit && editing) {
    return (
      <MemoryForm
        server={server}
        onClose={(keyboard) => {
          finished(keyboard);
          onEditing(false);
        }}
        onRestartDue={onRestartDue}
      />
    );
  }
  return (
    <span className={value}>
      <span className="truncate">
        {quantity(server.spec.resources.memory)}
        {server.status.node && <span className="ml-2 text-muted">on {server.status.node}</span>}
      </span>
      {canEdit && <EditButton label="Edit memory" onClick={() => onEditing(true)} buttonRef={pencil} />}
    </span>
  );
}

function MemoryForm({ server, onClose, onRestartDue }: { server: Server; onClose: (keyboard: boolean) => void; onRestartDue: (generation: number) => void }) {
  const was = toGigabytes(server.spec.resources.memory);
  const [gb, setGb] = useState(was);
  const [error, setError] = useState("");
  const update = useUpdateServer(server.org, server.name, { quiet: true });
  const save = (keyboard: boolean) => {
    const memory = fromGigabytes(gb);
    if (memory === fromGigabytes(was)) return onClose(keyboard);
    setError("");
    // A running game keeps the memory it started with.
    const running = server.status.phase === "Running";
    update.mutate(
      { spec: { resources: { ...server.spec.resources, memory } } },
      {
        onSuccess: (next) => {
          toast.info("Memory saved");
          if (running && next.generation) onRestartDue(next.generation);
          onClose(keyboard);
        },
        onError: (err) => setError(err instanceof Error ? err.message : "Something went wrong."),
      },
    );
  };
  return (
    <InlineForm onSave={save} onCancel={onClose} saving={update.isPending} error={error}>
      <span className="flex items-center gap-1.5">
        {/* The same choices as Settings → Resources. */}
        <Input
          aria-label="Memory in GB"
          autoFocus
          onFocus={(e) => e.currentTarget.select()}
          type="number"
          required
          min={0.5}
          step={0.5}
          value={gb}
          onChange={(e) => {
            setGb(e.target.value);
            setError("");
          }}
          className="w-20 font-mono tabular-nums"
        />
        <span className="text-muted">GB</span>
      </span>
    </InlineForm>
  );
}
