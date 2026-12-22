import { FitAddon } from "@xterm/addon-fit";
import { WebglAddon } from "@xterm/addon-webgl";
import { Terminal as Xterm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Maximize2, Minimize2, RotateCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useLocation } from "react-router";
import { Button, cx, StatusDot, Tip } from "../../components/ui";
import { serverPath } from "../../lib/api";
import { displayName } from "../../lib/format";
import { currentLook, onLook } from "../../lib/look";
import { useMe } from "../../lib/queries";
import { sawTerminal } from "../../lib/setupsteps";
import { useServerContext } from "./ServerPage";

/** The panel's own colour, from its stylesheet. */
const token = (name: string, fallback: string) => getComputedStyle(document.documentElement).getPropertyValue(`--color-${name}`).trim() || fallback;

/**
 * The sixteen colours a program can ask for, for each theme: on a light
 * page each is dark enough to read, and "white" is a grey.
 */
const ansi = {
  dark: {
    red: "#f0707a",
    green: "#7fd88f",
    yellow: "#e3b55a",
    blue: "#7aa7f5",
    magenta: "#c18cf0",
    cyan: "#5fe0c6",
    white: "#cdcfd3",
    brightRed: "#f7949c",
    brightGreen: "#a3e6af",
    brightYellow: "#edc982",
    brightBlue: "#a3c2f8",
    brightMagenta: "#d5aef5",
    brightCyan: "#8cf0dc",
    brightWhite: "#f2f4f9",
  },
  light: {
    red: "#c3283b",
    green: "#1f7a35",
    yellow: "#8a5a00",
    blue: "#225dcc",
    magenta: "#8a3dc0",
    cyan: "#0b7480",
    white: "#6b6f76",
    brightRed: "#a51d30",
    brightGreen: "#18672c",
    brightYellow: "#6f4a00",
    brightBlue: "#1b4cab",
    brightMagenta: "#70309f",
    brightCyan: "#075f69",
    brightWhite: "#8a8e95",
  },
};

/** The panel's colours around the text, and the sixteen for the theme shown. */
const theme = () => {
  const shown = currentLook().shown;
  const accent = token("accent", "#b98cff");
  return {
    background: token("bg", "#0b0c0f"),
    foreground: token("fg", "#e6e8ec"),
    cursor: accent,
    cursorAccent: token("bg", "#0b0c0f"),
    selectionBackground: /^#[0-9a-f]{6}$/i.test(accent) ? `${accent}4d` : "#b98cff4d",
    black: shown === "light" ? "#2b2e35" : token("raised", "#18191c"),
    brightBlack: token("faint", "#636568"),
    ...ansi[shown],
  };
};

/**
 * Whether the browser draws WebGL on a graphics card. Drawn in software
 * instead (no card, or it is turned off), the terminal comes out at the
 * wrong scale on a high-density screen.
 */
const graphicsCard = () => {
  try {
    const gl = document.createElement("canvas").getContext("webgl2");
    if (!gl) return false;
    const info = gl.getExtension("WEBGL_debug_renderer_info");
    const name = info ? String(gl.getParameter(info.UNMASKED_RENDERER_WEBGL)) : "";
    gl.getExtension("WEBGL_lose_context")?.loseContext();
    return !/swiftshader|llvmpipe|softpipe|software/i.test(name);
  } catch {
    return false;
  }
};

type KeyboardLock = { lock?: (keys: string[]) => Promise<void>; unlock?: () => void };
const keyboard = () => (navigator as Navigator & { keyboard?: KeyboardLock }).keyboard;

/** Whether the browser's full screen is still wanted once it has come. */
let wanted = false;

/**
 * The browser's own full screen, where Esc can still be the terminal's: a
 * browser that cannot keep Esc for the page (Safari, Firefox) leaves full
 * screen on it, so there the terminal only fills the window. Asked for in
 * the click itself, as browsers require.
 */
const browserFullScreen = () => {
  const keys = keyboard();
  if (!keys?.lock || !document.documentElement.requestFullscreen || document.fullscreenElement) return;
  wanted = true;
  document.documentElement
    .requestFullscreen({ navigationUI: "hide" })
    .then(() => {
      if (!wanted) throw new Error("left already");
      return keys.lock!(["Escape"]);
    })
    .catch(() => {
      if (document.fullscreenElement) void document.exitFullscreen().catch(() => {});
    });
};

const leaveBrowserFullScreen = () => {
  wanted = false;
  keyboard()?.unlock?.();
  if (document.fullscreenElement) void document.exitFullscreen().catch(() => {});
};

/**
 * A shell in the server's workspace, the same one SSH reaches. Full
 * screen is the same terminal filling the window, its session kept; it
 * ends from its button or on leaving the page, never from a key, as every
 * key is the terminal's.
 */
export default function Terminal() {
  const { server } = useServerContext();
  const container = useRef<HTMLDivElement>(null);
  const terminal = useRef<Xterm>(null);
  const [closed, setClosed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [full, setFull] = useState(false);
  const path = serverPath(server.org, server.name);
  const me = useMe().data?.user.id;
  useEffect(() => {
    if (me) sawTerminal(me);
  }, [me]);

  const here = useLocation();

  // Going to another page, or back, leaves full screen.
  useEffect(() => () => setFull(false), [here.key]);

  useEffect(() => {
    if (!full) return;
    const scroll = document.documentElement.style.overflow;
    document.documentElement.style.overflow = "hidden";
    return () => {
      document.documentElement.style.overflow = scroll;
      leaveBrowserFullScreen();
    };
  }, [full]);

  const toggle = () => {
    if (!full) browserFullScreen();
    setFull(!full);
    terminal.current?.focus();
  };

  useEffect(() => {
    // Drawn on the graphics card where the browser has one: lines and boxes
    // join up from row to row, as full-screen programs such as mc console
    // draw them. Without one, or when it is lost, the plain way, whose rows
    // are only as tall as the font so that the same lines still meet.
    const gpu = graphicsCard();
    const term = new Xterm({
      theme: theme(),
      fontFamily: '"IBM Plex Mono", ui-monospace, Menlo, monospace',
      fontSize: 13,
      lineHeight: gpu ? 1.25 : 1,
      cursorBlink: true,
      scrollback: 5000,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(container.current!);
    terminal.current = term;
    if (gpu) {
      try {
        const gl = new WebglAddon();
        gl.onContextLoss(() => {
          gl.dispose();
          term.options.lineHeight = 1;
          fit.fit();
        });
        term.loadAddon(gl);
      } catch {
        // The plain way.
        term.options.lineHeight = 1;
      }
    }
    fit.fit();
    setClosed(false);

    const scheme = location.protocol === "https:" ? "wss" : "ws";
    const socket = new WebSocket(`${scheme}://${location.host}/api/v1${path}/terminal`);
    socket.binaryType = "arraybuffer";
    const encoder = new TextEncoder();
    const sendSize = () => socket.readyState === WebSocket.OPEN && socket.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));

    socket.onopen = () => {
      sendSize();
      term.focus();
    };
    socket.onmessage = (e) => term.write(new Uint8Array(e.data as ArrayBuffer));
    socket.onclose = () => setClosed(true);
    const input = term.onData((data) => socket.readyState === WebSocket.OPEN && socket.send(encoder.encode(data)));
    const resize = term.onResize(sendSize);
    const observer = new ResizeObserver(() => fit.fit());
    observer.observe(container.current!);
    // Another theme or accent picked, or the system's changing while on Auto.
    const stopLook = onLook(() => {
      term.options.theme = theme();
    });

    return () => {
      stopLook();
      observer.disconnect();
      input.dispose();
      resize.dispose();
      socket.close();
      term.dispose();
      terminal.current = null;
    };
  }, [path, attempt]);

  const button = (
    <Tip text={full ? "Exit full screen" : "Full screen"} className={cx(!full && "absolute top-0.5 right-0.5 z-10")}>
      {(tip) => (
        <button
          type="button"
          {...tip}
          aria-label={full ? "Exit full screen" : "Full screen"}
          onClick={toggle}
          className="flex size-[22px] items-center justify-center rounded text-muted transition-colors hover:bg-raised hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
        >
          {full ? <Minimize2 className="size-3.5" /> : <Maximize2 className="size-3.5" />}
        </button>
      )}
    </Tip>
  );

  // One terminal in both: full screen only changes the boxes around it.
  // The button sits in the corner over the padding and the scrollbar's
  // strip, clear of the text.
  return (
    <div
      data-terminal
      data-full={full || undefined}
      className={cx(
        "flex flex-col bg-bg",
        full
          ? "fixed inset-0 z-[65] pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
          : "relative h-[calc(100dvh-330px)] min-h-80 overflow-hidden rounded-lg border border-line",
      )}
    >
      {full && (
        <div className="flex h-8 shrink-0 items-center gap-2 border-b border-line px-3 text-[13px]">
          <StatusDot phase={server.status.phase} />
          <span className="min-w-0 flex-1 truncate font-medium">{displayName(server)}</span>
          {button}
        </div>
      )}
      <div className={cx("relative min-h-0 flex-1", full ? "px-2 pt-1.5 pb-2" : "p-3")}>
        <div ref={container} className="size-full" />
        {closed && (
          <div className="absolute inset-x-0 bottom-0 flex items-center justify-between border-t border-line bg-surface px-4 py-2.5 text-[13px] text-muted">
            Session ended.
            <Button size="sm" icon={<RotateCw className="size-3.5" />} onClick={() => setAttempt((n) => n + 1)}>
              Reconnect
            </Button>
          </div>
        )}
      </div>
      {!full && button}
    </div>
  );
}
