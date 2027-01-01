import { Component, computed, input, signal } from '@angular/core';
import { CircuitDay, CircuitDays } from '../core/models';

/** Daily pump hours as one small bar chart per heating circuit, all on a 0–24 h scale. */
@Component({
  selector: 'app-circuit-days-chart',
  template: `
    @for (c of rows(); track c.circuit) {
      <div class="head" [id]="'hk' + c.circuit">
        <span>{{ c.name }}</span>
        <!-- the line doubles as readout for the hovered/focused day -->
        <span class="readout">{{ active()?.circuit === c.circuit ? active()!.text : c.average }}</span>
      </div>
      <div class="plot">
        <div class="scale"><span>24 h</span><span>12</span><span>0</span></div>
        <div class="bars" (pointerleave)="active.set(null)">
          @for (d of c.days; track d.date) {
            <div class="slot" tabindex="0" role="img" [attr.aria-label]="d.text"
              (pointerenter)="show(c.circuit, d.text)" (pointerdown)="show(c.circuit, d.text)"
              (focus)="show(c.circuit, d.text)" (blur)="active.set(null)">
              @if (d.hours === undefined) {
                <span class="none">·</span>
              } @else {
                <div class="bar" [class.thin]="d.coverage < 0.5" [style.height.%]="(d.hours / 24) * 100"></div>
              }
            </div>
          }
        </div>
      </div>
    }
    <div class="days"><span>{{ first() }}</span><span>heute</span></div>

    <details>
      <summary>Als Tabelle</summary>
      <div class="scroll">
        <table class="table">
          <thead>
            <tr>
              <th>Tag</th>
              @for (c of rows(); track c.circuit) { <th class="r">{{ c.name }}</th> }
            </tr>
          </thead>
          <tbody>
            @for (t of table(); track t.day) {
              <tr>
                <td>{{ t.day }}</td>
                @for (v of t.values; track $index) { <td class="r">{{ v }}</td> }
              </tr>
            }
          </tbody>
        </table>
      </div>
    </details>
  `,
  styles: `
    :host { display: block; }
    .head { scroll-margin-top: 76px; display: flex; justify-content: space-between; gap: 12px; margin: 14px 0 6px; font-size: 13px; }
    .readout { color: var(--muted); font-variant-numeric: tabular-nums; text-align: right; }
    .plot { display: flex; gap: 8px; height: 84px; }
    .scale {
      width: 30px; display: flex; flex-direction: column; justify-content: space-between; text-align: right;
      font-size: 11px; line-height: 1; color: var(--muted); flex: none;
    }
    .bars {
      flex: 1; min-width: 0; display: flex; border-bottom: 1px solid var(--muted);
      background: linear-gradient(var(--border), var(--border)) 0 0 / 100% 1px no-repeat,
        linear-gradient(var(--border), var(--border)) 0 50% / 100% 1px no-repeat;
    }
    .slot { flex: 1; min-width: 0; padding: 0 1px; display: flex; align-items: flex-end; justify-content: center; }
    .slot:hover, .slot:focus-visible { background: var(--surface-2); outline: none; }
    .slot:focus-visible { box-shadow: inset 0 0 0 2px var(--accent); }
    .bar { width: 100%; max-width: 24px; background: var(--accent); border-radius: 4px 4px 0 0; }
    .bar.thin { opacity: 0.45; }
    .none { color: var(--muted); font-size: 12px; line-height: 1; }
    .days { display: flex; justify-content: space-between; margin: 6px 0 0 38px; font-size: 11px; color: var(--muted); }
    details { margin-top: 12px; font-size: 13px; }
    summary { cursor: pointer; color: var(--muted); }
    .scroll { overflow-x: auto; margin-top: 8px; }
    td { white-space: nowrap; }
  `,
})
export class CircuitDaysChart {
  readonly circuits = input<CircuitDays[]>([]);
  readonly names = input<Record<string, string>>({});

  protected readonly active = signal<{ circuit: number; text: string } | null>(null);

  protected readonly rows = computed(() =>
    this.circuits().map((c) => ({
      circuit: c.circuit,
      name: this.names()[String(c.circuit)] || `Heizkreis ${c.circuit}`,
      average: average(c.days),
      days: c.days.map((d) => ({ ...d, text: describe(d) })),
    })),
  );

  protected readonly first = computed(() => {
    const d = this.circuits()[0]?.days[0];
    return d ? dayLabel(d.date) : '';
  });

  /** Newest day first, one value per circuit. */
  protected readonly table = computed(() => {
    const circuits = this.circuits();
    return (circuits[0]?.days ?? [])
      .map((d, i) => ({
        day: dayLabel(d.date),
        values: circuits.map((c) => hours(c.days[i]?.hours)),
      }))
      .reverse();
  });

  protected show(circuit: number, text: string): void {
    this.active.set({ circuit, text });
  }
}

function dayLabel(date: string): string {
  return new Date(date + 'T00:00:00').toLocaleDateString('de-DE', { weekday: 'short', day: '2-digit', month: '2-digit' });
}

function hours(h: number | undefined): string {
  return h === undefined ? '–' : `${h.toLocaleString('de-DE')} h`;
}

function describe(d: CircuitDay): string {
  if (d.hours === undefined) return `${dayLabel(d.date)}: keine Daten`;
  const gaps = d.coverage < 0.9 ? ` (${Math.round(d.coverage * 100)} % Daten)` : '';
  return `${dayLabel(d.date)}: ${hours(d.hours)}${gaps}`;
}

/** Mean over the complete days; today is still running and does not count. */
function average(days: CircuitDay[]): string {
  const full = days.slice(0, -1).filter((d) => d.hours !== undefined && d.coverage >= 0.9);
  if (!full.length) return '';
  const mean = full.reduce((sum, d) => sum + d.hours!, 0) / full.length;
  return `Ø ${hours(Math.round(mean * 10) / 10)} pro Tag`;
}
