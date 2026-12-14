/**
 * Instrument-style corner brackets.
 *
 * Used on the live bid panel and nowhere else. Repeat it across a screen and it stops
 * reading as framing and starts reading as costume.
 */
export function HudCorners() {
  return (
    <span aria-hidden="true">
      <span className="hud-corner hud-corner-tl" />
      <span className="hud-corner hud-corner-tr" />
      <span className="hud-corner hud-corner-bl" />
      <span className="hud-corner hud-corner-br" />
    </span>
  );
}
