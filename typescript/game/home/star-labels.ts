type Point = {x: number; y: number};
type Box = {left: number; top: number; width: number; height: number};
type NamedPoint = Point & {key: string; name: string};

// Inputs are pixel positions on the zoomed plane. Text stays the same size at
// every zoom. Try nearby slots on both sides before accepting any collision.
export const labelFont = "12px ui-monospace, monospace";
export function placeStarLabels(stars: NamedPoint[], markers: Point[], width: number, height: number) {
  const context = document.createElement("canvas").getContext("2d");
  if (context) context.font = labelFont;
  const occupied: Box[] = markers.map(p => ({left:p.x-6, top:p.y-6, width:12, height:12}));
  return stars.map(star => {
    const w = Math.ceil(context?.measureText(star.name).width ?? star.name.length * 8) + 4, h = 16;
    let best = {left:0, top:0, width:w, height:h}, bestScore = Infinity;
    for (const row of [0, 1, -1, 2, -2, 3, -3, 4, -4]) {
      for (const dx of [16, -16-w]) {
        const left = Math.max(0, Math.min(width-w, star.x+dx));
        const top = Math.max(0, Math.min(height-h, star.y-h/2+row*h));
        let score = 0;
        for (const box of occupied) {
          const overlapX = Math.min(left+w, box.left+box.width) - Math.max(left, box.left);
          const overlapY = Math.min(top+h, box.top+box.height) - Math.max(top, box.top);
          if (overlapX > 0 && overlapY > 0) score += overlapX * overlapY;
        }
        if (score < bestScore) {
          best = {left, top, width:w, height:h};
          bestScore = score;
        }
        if (bestScore === 0) break;
      }
      if (bestScore === 0) break;
    }
    occupied.push(best);
    return {...star, ...best};
  });
}
