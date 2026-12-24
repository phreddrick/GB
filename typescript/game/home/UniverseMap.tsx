import { Fragment, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, type PointerEvent } from "react";
import type { components } from "../../shared/contract";
import { labelFont, placeStarLabels } from "./star-labels";
import { shipLabel } from "./ship-label";

import type { FleetSelection } from "./MapOrders";

type Chart = components["schemas"]["SystemChart"];
type Point = { x: number; y: number };
type Bounds = Point & { extent: number };
// Unexplored points have no server ID. Their visible tuple also matches a
// newly explored star after an actor refresh, without granting route access.
function inspectionKey(star: Point & { name?: string }) {
  return JSON.stringify([star.x, star.y, star.name]);
}

const maxZoom = 16;

// Fit every authorized layer on the same 2:1 field, with room around its edges.
function fitBounds(points: Point[]): Bounds {
  let left = points[0].x, right = left, bottom = points[0].y, top = bottom;
  for (const {x, y} of points) {
    left = Math.min(left, x); right = Math.max(right, x);
    bottom = Math.min(bottom, y); top = Math.max(top, y);
  }
  return { x: (left + right) / 2, y: (bottom + top) / 2,
    extent: Math.max((right - left) / 160, (top - bottom) / 76) || 1 };
}

function position(point: Point, bounds: Bounds) {
  return { left: 50 + (point.x - bounds.x) / bounds.extent / 2, top: 50 - (point.y - bounds.y) / bounds.extent };
}

function markerStyle(point: Point, bounds: Bounds) {
  const { left, top } = position(point, bounds);
  return { left: left + "%", top: top + "%" };
}

function settlementLabel(settled?: boolean) {
  if (settled === undefined) return "Explored · settlement unknown";
  return settled ? "Settled by your race" : "Explored · no settlement";
}

type NamedStar = Point & {name: string};
function StarLabels({ chart, namedDots, bounds, selected }: {
  chart: Chart; namedDots: NamedStar[]; bounds: Bounds; selected?: string;
}) {
  const layer = useRef<SVGSVGElement>(null);
  const [size, setSize] = useState({width:0, height:0});
  useLayoutEffect(() => {
    const svg = layer.current!;
    const measure = () => {
      const {width, height} = svg.getBoundingClientRect();
      setSize(old => old.width === width && old.height === height ? old : {width, height});
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(svg);
    return () => observer.disconnect();
  }, []);
  const labels = useMemo(() => {
    if (!size.width || !size.height) return [];
    const pixels = (p: Point) => {
      const pos = position(p, bounds);
      return {x:pos.left * size.width / 100, y:pos.top * size.height / 100};
    };
    const unexplored = chart.unexplored ?? [];
    const names = chart.stars.map(s => ({...pixels(s), key:String(s.id), name:s.name}));
    for (const s of namedDots) names.push({...pixels(s), key:inspectionKey(s), name:s.name});
    const markers = [...chart.stars, ...unexplored, ...(chart.interstellar ?? [])].map(pixels);
    return placeStarLabels(names, markers, size.width, size.height);
  }, [chart, namedDots, bounds, size]);
  // Paint the selected name last, even when a crowded phone viewport has no free slot.
  const ordered = [...labels.filter(s => s.key !== selected), ...labels.filter(s => s.key === selected)];
  return <svg ref={layer} className="star-labels" aria-hidden="true" focusable="false" style={{font:labelFont}}>
    {ordered.map(s => <g key={s.key} data-selected={s.key === selected}>
      {Math.abs(s.top + s.height/2 - s.y) > s.height/2 &&
        <line x1={s.x} y1={s.y} x2={Math.max(s.left, Math.min(s.x, s.left+s.width))} y2={s.top+s.height/2}/>}
      <text x={s.left+2} y={s.top+s.height/2} dominantBaseline="central">{s.name}</text>
    </g>)}
  </svg>;
}

function ShipRoutes({ ships, bounds, selected }: { ships: NonNullable<Chart["interstellar"]>; bounds: Bounds; selected?: number }) {
  // Paint the selected route last so it remains visible on a shared course.
  const routes = ships.filter(ship => ship.destination && (ship.x !== ship.destination.x || ship.y !== ship.destination.y))
    .sort((a, b) => Number(a.number === selected) - Number(b.number === selected));
  if (!routes.length) return null;
  return <svg className="ship-routes" aria-hidden="true" focusable="false">
    <defs><marker id="route-arrow" viewBox="0 0 10 10" refX="7" refY="5" markerWidth="9" markerHeight="9"
      markerUnits="userSpaceOnUse" orient="auto"><path d="M0 0 L10 5 L0 10 Z" fill="context-stroke" /></marker></defs>
    {routes.map(ship => {
      const from = position(ship, bounds), to = position(ship.destination!, bounds);
      const midX = (from.left + to.left) / 2 + "%", midY = (from.top + to.top) / 2 + "%";
      return <g key={ship.number} data-selected={ship.number === selected}>
        <line x1={from.left + "%"} y1={from.top + "%"} x2={midX} y2={midY} markerEnd="url(#route-arrow)" />
        <line x1={midX} y1={midY} x2={to.left + "%"} y2={to.top + "%"} />
      </g>;
    })}
  </svg>;
}

function worldAt(field: HTMLElement, plane: HTMLElement, bounds: Bounds,
  screen: Point = {x: field.clientWidth / 2, y: field.clientHeight / 2}): Point {
  const left = (field.scrollLeft + screen.x) / plane.offsetWidth;
  const top = (field.scrollTop + screen.y) / plane.offsetHeight;
  return { x: bounds.x + (left - .5) * 200 * bounds.extent, y: bounds.y - (top - .5) * 100 * bounds.extent };
}

function anchorAt(field: HTMLElement, plane: HTMLElement, point: Point, bounds: Bounds,
  screen: Point = {x: field.clientWidth / 2, y: field.clientHeight / 2}) {
  const { left, top } = position(point, bounds);
  field.scrollTo(plane.offsetWidth * left / 100 - screen.x, plane.offsetHeight * top / 100 - screen.y);
}

function StarChart({ chart, bounds, open, fleet }: { chart: Chart; fleet: FleetSelection; bounds: Bounds; open: (id: number) => void }) {
  const { stars, unexplored = [], interstellar = [] } = chart;
  // Identical visible tuples have no distinguishing identity on this read.
  const namedDots = useMemo(() => {
    const names = new Map<string, NamedStar>();
    for (const s of chart.unexplored ?? []) {
      if (s.name) names.set(inspectionKey(s), {...s, name:s.name});
    }
    return [...names.values()];
  }, [chart.unexplored]);
  const [selection, setSelection] = useState<string>();
  const inspected = namedDots.find(s => inspectionKey(s) === selection);
  const explored = inspected ? undefined : stars.find(s => String(s.id) === selection) ??
    stars.find(s => inspectionKey(s) === selection) ?? stars[0];
  const star = explored ?? inspected ?? namedDots[0];
  const selectedKey = explored ? String(explored.id) : star && inspectionKey(star);
  if (selection !== selectedKey) setSelection(selectedKey);
  const [zoom, setZoom] = useState(1);
  // Several wheel events can arrive before React lays out the new scale.
  const requestedZoom = useRef(1);
  const field = useRef<HTMLDivElement>(null);
  const plane = useRef<HTMLDivElement>(null);
  const previousBounds = useRef(bounds);
  const zoomAnchor = useRef<{ world: Point; screen?: Point } | null>(null);
  const drag = useRef<{ id: number; x: number; y: number; left: number; top: number } | null>(null);
  const dragged = useRef(false);

  function changeZoom(next: number, screen?: Point) {
    next = Math.max(1, Math.min(maxZoom, next));
    if (!field.current || !plane.current || next === requestedZoom.current) return;
    requestedZoom.current = next;
    const world = !screen && zoom === 1 && star ? star : worldAt(field.current, plane.current, bounds, screen);
    zoomAnchor.current = next === zoom ? null : { world, screen };
    setZoom(next);
  }

  const wheelZoom = useEffectEvent((event: WheelEvent) => {
    if (!event.ctrlKey || event.deltaY === 0 || !field.current) return;
    event.preventDefault();
    const rect = field.current.getBoundingClientRect();
    const screen = {x: event.clientX - rect.left - field.current.clientLeft, y: event.clientY - rect.top - field.current.clientTop};
    // A mouse detent (typically 100–120 pixels, or line/page units) moves
    // one octave. Trackpad pinch events contribute fractions of that step.
    const steps = event.deltaMode === WheelEvent.DOM_DELTA_PIXEL
      ? Math.max(-1, Math.min(1, event.deltaY / 100)) : Math.sign(event.deltaY);
    changeZoom(requestedZoom.current * 2 ** -steps, screen);
  });
  useEffect(() => {
    const viewport = field.current;
    function onWheel(event: WheelEvent) { wheelZoom(event); }
    viewport?.addEventListener("wheel", onWheel, {passive: false});
    return () => viewport?.removeEventListener("wheel", onWheel);
  }, []);

  // On a new actor snapshot keep looking at the same world location, even
  // when a moving ship changes the fitted bounds. Native scroll limits clamp
  // the center if it would fall beyond the new map.
  useLayoutEffect(() => {
    const viewport = field.current!, surface = plane.current!;
    if (zoom > 1) {
      const anchor = zoomAnchor.current ?? {world: worldAt(viewport, surface, previousBounds.current)};
      anchorAt(viewport, surface, anchor.world, bounds, anchor.screen);
    } else {
      viewport.scrollTo(0, 0);
    }
    previousBounds.current = bounds;
    zoomAnchor.current = null;
  }, [zoom, bounds.x, bounds.y, bounds.extent]);

  function pointerDown(event: PointerEvent<HTMLDivElement>) {
    dragged.current = false;
    if (zoom === 1 || event.pointerType !== "mouse" || event.button !== 0 || !plane.current?.contains(event.target as Node)) return;
    const viewport = event.currentTarget;
    drag.current = { id: event.pointerId, x: event.clientX, y: event.clientY, left: viewport.scrollLeft, top: viewport.scrollTop };
    // Keep a stationary click targeted at its original star.
    (event.target as Element).setPointerCapture(event.pointerId);
  }

  function pointerMove(event: PointerEvent<HTMLDivElement>) {
    const start = drag.current;
    if (!start || event.pointerId !== start.id || !(event.buttons & 1)) return;
    const dx = event.clientX - start.x, dy = event.clientY - start.y;
    if (!dragged.current && Math.hypot(dx, dy) < 5) return;
    dragged.current = true;
    event.currentTarget.scrollTo(start.left - dx, start.top - dy);
  }

  return <>
    <div className="universe-zoom" role="group" aria-label="Map zoom">
      <button type="button" onClick={() => changeZoom(zoom / 2)} disabled={zoom === 1}>Zoom out</button>
      <output aria-label="Zoom level">{Number(zoom.toFixed(2))}×</output>
      <button type="button" onClick={() => changeZoom(zoom * 2)} disabled={zoom === maxZoom}>Zoom in</button>
      <button type="button" onClick={() => changeZoom(1)} disabled={zoom === 1}>Fit map</button>
    </div>
    <p className="map-pan-hint" id="map-pan-hint">Hold Ctrl and scroll to zoom.{zoom > 1 && " Drag to pan, or focus the chart and use the arrow keys."}</p>
    <div className="universe-window">
      <div className="star-field" role="group" aria-label="Star positions" ref={field}
        tabIndex={zoom > 1 ? 0 : undefined} aria-describedby={zoom > 1 ? "map-pan-hint" : undefined}
        data-zoomed={zoom > 1} onPointerDown={pointerDown} onPointerMove={pointerMove}
        onLostPointerCapture={() => { drag.current = null; }}
        onClickCapture={event => { if (dragged.current && event.detail > 0) event.stopPropagation(); }}>
        <div className="star-plane" ref={plane} style={{ width: zoom * 100 + "%", height: zoom * 100 + "%" }}>
          <ShipRoutes ships={interstellar} bounds={bounds} selected={fleet.selected?.ship.number} />
          <StarLabels chart={chart} namedDots={namedDots} bounds={bounds} selected={selectedKey} />
          {unexplored.filter(point => !point.name).map((point, i) =>
            <span key={i} className="unexplored-dot" aria-hidden="true" style={markerStyle(point, bounds)} />)}
          {namedDots.map((point, index) => {
            const key = inspectionKey(point);
            return <button type="button" className="inspect-star" key={key} style={markerStyle(point, bounds)}
              aria-label={`Inspect ${point.name}, unexplored, at ${point.x}, ${point.y}`}
              aria-pressed={key === selectedKey} onClick={() => setSelection(key)}
              tabIndex={point === (inspected ?? namedDots[0]) ? 0 : -1}
              onKeyDown={event => {
                if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
                event.preventDefault();
                const next = (index + (event.key === "ArrowRight" ? 1 : -1) + namedDots.length) % namedDots.length;
                plane.current!.querySelectorAll<HTMLButtonElement>(".inspect-star")[next].focus();
                setSelection(inspectionKey(namedDots[next]));
              }}><span className="unexplored-dot" aria-hidden="true" /></button>;
          })}
          {stars.map(s => <button key={s.id} type="button" className="map-star" data-settlement={s.settled === undefined ? "unknown" : s.settled ? "settled" : "none"}
            aria-description={settlementLabel(s.settled)} style={markerStyle(s, bounds)}
            aria-label={fleet.pickTarget ? `Choose ${s.name} as destination, star ${s.id}` : `Open ${s.name} at ${s.x}, ${s.y}`} data-selected={String(s.id) === selectedKey}
            onFocus={() => setSelection(String(s.id))} onClick={() => fleet.pickTarget ? fleet.pickTarget(String(s.id)) : open(s.id)} title={fleet.pickTarget ? "Choose destination" : `Open ${s.name} system`}><span /></button>)}
          {interstellar.map(ship => <button key={ship.number} type="button" className="space-marker"
            aria-describedby={ship.destination ? "route-" + ship.number : undefined}
            aria-label={"Select " + shipLabel(ship)} aria-pressed={fleet.selected?.ship.number === ship.number}
            onClick={() => fleet.onSelect({ship, origin: "space", location: "Interstellar space"})} style={markerStyle(ship, bounds)}>
            <i className="space-ship" /><small>#{ship.number}</small></button>)}
        </div>
      </div>
      <span className="axis axis-y" aria-hidden="true">+Y ↑</span><span className="axis axis-x" aria-hidden="true">+X →</span>
    </div>
    {star ? <div className="chart-controls"><label>Selected star<select value={selectedKey} onChange={event => {
      const key = event.target.value;
      const selected = stars.find(s => String(s.id) === key) ?? namedDots.find(s => inspectionKey(s) === key);
      if (!selected) return;
      setSelection(key);
      if (zoom > 1) anchorAt(field.current!, plane.current!, selected, bounds);
    }}>
      {stars.map(s => <option key={s.id} value={s.id}>{s.name} ({s.x}, {s.y}) · {settlementLabel(s.settled)}</option>)}
      {namedDots.length > 0 && <optgroup label="Unexplored">{namedDots.map(s =>
        <option key={inspectionKey(s)} value={inspectionKey(s)}>{s.name} ({s.x}, {s.y}) · Unexplored</option>)}</optgroup>}
    </select></label>
      {explored ? <button onClick={() => open(explored.id)}>Open {star.name} system</button> :
        <p role="status">{star.name} · Unexplored · X {star.x} · Y {star.y}</p>}
      {explored && <dl className="coordinates" aria-label="System coordinates"><div><dt>X</dt><dd>{star.x}</dd></div><div><dt>Y</dt><dd>{star.y}</dd></div></dl>}
    </div> : <p>Explore a star to open its system.</p>}
  </>;
}

export function UniverseMap({ chart, open, fleet }: { chart: Chart; fleet: FleetSelection; open: (id: number) => void }) {
  const { stars, unexplored = [], interstellar = [] } = chart;
  const bounds = useMemo(() => {
    const points = [...chart.stars, ...(chart.unexplored ?? []), ...(chart.interstellar ?? [])];
    return points.length ? fitBounds(points) : undefined;
  }, [chart]);
  return <section className="panel universe-map" aria-labelledby="chart-title">
    <h2 id="chart-title">{stars.length ? "Star chart" : "No explored systems"}</h2>
    <p className="chart-legend">
      {(!stars.length || stars.some(s => s.settled !== undefined)) && <>
        <span><i className="explored-key" aria-hidden="true" />Explored · no settlement</span>
        <span><i className="settled-key" aria-hidden="true" />Settled by your race</span>
      </>}
      {stars.some(s => s.settled === undefined) && <span><i className="unknown-key" aria-hidden="true" />Explored · settlement unknown</span>}
      {interstellar.some(sh => sh.destination) && <span><b aria-hidden="true">→</b> Ordered course</span>}
      {chart.unexplored && <span><i className="unexplored-dot" aria-hidden="true" />{unexplored.length} unexplored</span>}
      {interstellar.length > 0 && <span><i className="space-ship" aria-hidden="true" />{interstellar.length} interstellar</span>}
    </p>
    {unexplored.some(s => s.name) && <p className="map-pan-hint">Inspect a dim dot or choose a star from the list. Use ← and → between dim dots.</p>}
    {fleet.pickTarget && <p role="status">Pick an explored star for ship #{fleet.selected?.ship.number}.</p>}
    {bounds ? <StarChart chart={chart} bounds={bounds} open={open} fleet={fleet} /> : <p>Explore a star to open its system.</p>}
    {interstellar.length > 0 && <><h3>Interstellar ships</h3><ul className="fleet" aria-label="Interstellar ships">
      {interstellar.map(sh => <li key={sh.number}><button type="button" aria-pressed={fleet.selected?.ship.number === sh.number} onClick={() => fleet.onSelect({ship: sh, origin: "space", location: "Interstellar space"})}>{shipLabel(sh)}</button><span>X {sh.x} · Y {sh.y}</span>
        {sh.destination && <span id={"route-" + sh.number}>Destination: {sh.destination.label} · X {sh.destination.x} · Y {sh.destination.y}</span>}</li>)}
    </ul></>}
  </section>;
}
