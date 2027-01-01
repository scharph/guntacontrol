import { Component, computed, input, signal } from '@angular/core';
import { CircuitRuns, CircuitSpan } from '../core/models';

interface Tip {
  circuit: number;
  left: number; // percent of the track
  text: string;
}

/**
 * Pump timeline per heating circuit: filled = running, pale track = off, blank = no
 * data. The tracks use the plot margins of TimeChart, so both line up when stacked.
 */
@Component({
  selector: 'app-circuit-timeline',
  template: `
    @for (r of rows(); track r.circuit) {
      <div class="row-head">
        <span>{{ r.name }}</span>
        <strong>{{ r.hours }} h</strong>
      </div>
      <div class="track" (pointermove)="hover($event, r.circuit)" (pointerdown)="hover($event, r.circuit)"
        (pointerleave)="tip.set(null)">
        <svg viewBox="0 0 1000 10" preserveAspectRatio="none" role="img"
          [attr.aria-label]="r.name + ': Pumpe lief ' + r.hours + ' Stunden'">
          <path class="off" [attr.d]="r.off" />
          <path class="on" [attr.d]="r.on" />
        </svg>
        @if (tip(); as t) {
          @if (t.circuit === r.circuit) {
            <div class="cursor" [style.left.%]="t.left"></div>
            <div class="tip" [style.left.%]="t.left" [style.transform]="'translateX(-' + t.left + '%)'">{{ t.text }}</div>
          }
        }
      </div>
    }
    <div class="legend">
      <span><i class="on"></i>Pumpe ein</span>
      <span><i class="off"></i>aus</span>
      <span><i class="none"></i>keine Daten</span>
    </div>
  `,
  styles: `
    :host { display: block; }
    .row-head { display: flex; justify-content: space-between; margin: 10px 1.2% 4px 4.8%; font-size: 13px; }
    .row-head strong { font-variant-numeric: tabular-nums; }
    .track { position: relative; margin: 0 1.2% 0 4.8%; height: 18px; touch-action: pan-y; }
    svg { width: 100%; height: 100%; display: block; }
    path.on { fill: var(--accent); }
    path.off { fill: var(--border); }
    .cursor { position: absolute; top: -3px; bottom: -3px; width: 1px; background: var(--text); pointer-events: none; }
    .tip {
      position: absolute; bottom: calc(100% + 6px); z-index: 2; pointer-events: none; white-space: nowrap;
      background: var(--surface); color: var(--text); border: 1px solid var(--border); border-radius: 8px;
      box-shadow: var(--shadow); padding: 4px 8px; font-size: 12px;
    }
    .legend { display: flex; flex-wrap: wrap; gap: 14px; margin: 12px 1.2% 0 4.8%; font-size: 12px; color: var(--muted); }
    .legend span { display: inline-flex; align-items: center; gap: 6px; }
    .legend i { width: 12px; height: 10px; border-radius: 2px; }
    .legend i.on { background: var(--accent); }
    .legend i.off { background: var(--border); }
    .legend i.none { border: 1px dashed var(--muted); }
  `,
})
export class CircuitTimeline {
  readonly circuits = input<CircuitRuns[]>([]);
  readonly names = input<Record<string, string>>({});
  readonly from = input<number>(0);
  readonly to = input<number>(0);

  protected readonly tip = signal<Tip | null>(null);

  protected readonly rows = computed(() =>
    this.circuits().map((c) => ({
      circuit: c.circuit,
      name: this.names()[String(c.circuit)] || `Heizkreis ${c.circuit}`,
      hours: c.hours.toLocaleString('de-DE'),
      on: this.path(c.spans, true),
      off: this.path(c.spans, false),
    })),
  );

  private path(spans: CircuitSpan[], on: boolean): string {
    const from = this.from();
    const scale = 1000 / (this.to() - from || 1);
    return spans
      .filter((s) => s.on === on)
      .map((s) => {
        const a = ((s.from - from) * scale).toFixed(2);
        const b = ((s.to - from) * scale).toFixed(2);
        return `M${a},0H${b}V10H${a}Z`;
      })
      .join('');
  }

  protected hover(e: PointerEvent, circuit: number): void {
    const box = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const x = Math.min(1, Math.max(0, (e.clientX - box.left) / box.width));
    const t = this.from() + x * (this.to() - this.from());
    const span = this.circuits()
      .find((c) => c.circuit === circuit)
      ?.spans.find((s) => s.from <= t && t < s.to);
    this.tip.set({
      circuit,
      left: x * 100,
      text: span
        ? `${span.on ? 'Ein' : 'Aus'} · ${time(span.from)} – ${time(span.to)} (${duration(span.to - span.from)})`
        : `${time(t)}: keine Daten`,
    });
  }
}

function time(ms: number): string {
  return new Date(ms).toLocaleString('de-DE', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

function duration(ms: number): string {
  const min = Math.max(1, Math.round(ms / 60_000));
  return min < 60 ? `${min} min` : `${Math.floor(min / 60)} h ${min % 60} min`;
}
