import fabric from "../assets/software/fabric.svg";
import folia from "../assets/software/folia.svg";
import forge from "../assets/software/forge.svg";
import neoforge from "../assets/software/neoforge.svg";
import paper from "../assets/software/paper.svg";
import purpur from "../assets/software/purpur.svg";
import quilt from "../assets/software/quilt.svg";
import vanilla from "../assets/software/vanilla.svg";
import type { Loader } from "../lib/api";
import { cx } from "./ui";

// Each project's own mark, unchanged in colour (assets/software/README.md
// says where each is from and on what terms). One that would vanish on one
// of the themes sits on a tile of its own, the same in both.
const logos: Record<Loader, { src: string; tile?: string }> = {
  vanilla: { src: vanilla },
  paper: { src: paper },
  fabric: { src: fabric },
  neoforge: { src: neoforge },
  forge: { src: forge, tile: "bg-[#eef0f3]" },
  purpur: { src: purpur },
  quilt: { src: quilt },
  folia: { src: folia, tile: "bg-[#23262b]" },
};

/**
 * The logo of a kind of server, beside its name: decorative, since the name
 * says which it is. Nothing for one it has no logo for.
 */
export function SoftwareLogo({ loader, size = 20, className }: { loader?: string | null; size?: number; className?: string }) {
  const logo = loader ? logos[loader as Loader] : undefined;
  if (!logo) return null;
  return (
    <span className={cx("inline-flex shrink-0 items-center justify-center rounded-sm", logo.tile, className)} style={{ width: size, height: size }}>
      <img src={logo.src} alt="" data-software={loader} draggable={false} className={logo.tile ? "size-[78%]" : "size-full"} />
    </span>
  );
}
