// ---- flyout aim ----
//
// A pointer on its way to an open flyout crosses other rows. aimingAt says
// whether it is still heading for the flyout — the classic submenu "safe
// triangle": the pointer is inside the triangle from where it was a moment
// ago to the flyout's near edge. A pointer that has stopped makes no
// triangle, so it is not aiming, and the row under it wins.

export interface PointerSample {
  x: number;
  y: number;
  /** ms, performance.now() */
  t: number;
}

export interface FlyoutRect {
  left: number;
  top: number;
  bottom: number;
}

/** How far back aim looks for "where the pointer was". */
export const AIM_LOOKBACK_MS = 100;

/** recordPointer appends a sample and keeps only the last few. */
export function recordPointer(trail: ReadonlyArray<PointerSample>, s: PointerSample, keep = 8): PointerSample[] {
  const out = [...trail, s];
  return out.length > keep ? out.slice(out.length - keep) : out;
}

/** aimingAt: is the latest pointer sample inside the triangle from the
 * sample ~AIM_LOOKBACK_MS earlier to the flyout's left edge (padded)? */
export function aimingAt(trail: ReadonlyArray<PointerSample>, now: number, rect: FlyoutRect, pad = 8): boolean {
  if (trail.length < 2) return false;
  const p = trail[trail.length - 1];
  // A pointer that has not moved lately is resting, not travelling.
  if (now - p.t > AIM_LOOKBACK_MS) return false;
  let a = trail[0];
  for (const s of trail) {
    if (p.t - s.t >= AIM_LOOKBACK_MS) a = s;
  }
  if (p.x >= rect.left || a.x >= rect.left) return false;
  const b = { x: rect.left, y: rect.top - pad };
  const c = { x: rect.left, y: rect.bottom + pad };
  const cross = (o: { x: number; y: number }, u: { x: number; y: number }, v: { x: number; y: number }) =>
    (u.x - o.x) * (v.y - o.y) - (u.y - o.y) * (v.x - o.x);
  const area = cross(a, b, c);
  if (Math.abs(area) < 1) return false;
  const d1 = cross(a, b, p);
  const d2 = cross(b, c, p);
  const d3 = cross(c, a, p);
  const neg = d1 < 0 || d2 < 0 || d3 < 0;
  const pos = d1 > 0 || d2 > 0 || d3 > 0;
  return !(neg && pos);
}
