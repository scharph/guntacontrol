import { Component, computed, DestroyRef, inject, signal, viewChild } from '@angular/core';
import { DecimalPipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { BoilerService } from '../core/api';
import { ToastService } from '../core/toast';
import { errorText } from '../core/errors';
import {
  CIRCUITS,
  HK_PROGRAMS,
  MAIN_PROGRAMS,
  PROGRAM_STATE_CHANNEL,
  PROGRAM_SYN,
  PROGRAMS,
  RELEASE_MODES,
  RELEASE_SYN,
  TILES,
} from '../core/config';
import { CircuitDay, CircuitDef, CircuitSetpoint, ModeOption } from '../core/models';
import { Confirmation, ConfirmDialog } from '../ui/confirm-dialog';

// Mode changes that interrupt heating are confirmed first; all others apply at once and
// can be undone from the toast.
const CONFIRM_PROGRAM: Record<number, Confirmation> = {
  0: {
    title: 'Kessel ausschalten?',
    text: 'Der Betriebsmodus wird auf „Aus“ gestellt. Heizung und Warmwasser werden nicht mehr versorgt, bis du wieder einen anderen Modus wählst.',
    confirm: 'Ausschalten',
  },
  7: {
    title: 'Rostreinigung starten?',
    text: 'Der Kessel verlässt dafür den bisherigen Betriebsmodus.',
    confirm: 'Rostreinigung starten',
  },
  8: {
    title: 'Auf Handbetrieb umstellen?',
    text: 'Der Kessel verlässt dafür den bisherigen Betriebsmodus. Stelle danach wieder auf „Normal“ zurück.',
    confirm: 'Auf Handbetrieb umstellen',
  },
};
const CONFIRM_RELEASE: Record<number, Confirmation> = {
  1: {
    title: 'Kessel sperren?',
    text: 'Der Kessel springt nicht mehr an, bis die Freigabe wieder auf „Auto“ oder „Dauer“ steht.',
    confirm: 'Sperren',
  },
};
// Going back into these would start something again rather than restore a state.
const NO_UNDO_TO = [6, 7, 8];

@Component({
  selector: 'app-overview',
  imports: [DecimalPipe, RouterLink, ConfirmDialog],
  templateUrl: './overview.html',
  styleUrl: './overview.scss',
})
export class OverviewPage {
  protected readonly boiler = inject(BoilerService);
  private readonly toast = inject(ToastService);

  private readonly confirm = viewChild.required(ConfirmDialog);

  protected readonly moreModes = signal(false);
  /** Mode buttons: the everyday ones, the active one, and all others when expanded. */
  protected readonly modes = computed(() => {
    const active = this.activeProgram()?.value;
    const main = MAIN_PROGRAMS.map((v) => PROGRAMS.find((m) => m.value === v)!);
    const rest = PROGRAMS.filter((m) => !MAIN_PROGRAMS.includes(m.value));
    return [...main, ...rest.filter((m) => this.moreModes() || m.value === active)];
  });
  protected readonly HK_PROGRAMS = HK_PROGRAMS;
  protected readonly TILES = TILES;
  protected readonly RELEASE_MODES = RELEASE_MODES;
  protected readonly RELEASE_SYN = RELEASE_SYN;

  /** Hot-water tanks with a connected sensor ("Warmwasser N" not 120 / -20 °C). */
  protected readonly tanks = computed(() =>
    Object.entries(this.boiler.dhw())
      .map(([i, d]) => ({ index: Number(i), syn: `BK${i}06`, channel: `Warmwasser ${i}`, ...d }))
      .filter((t) => {
        const v = this.boiler.num(t.channel);
        return v != null && v > -20 && v < 120;
      }),
  );

  // Heating circuits to show, filtered by the server's overview.circuits config.
  // An empty selection means "show all".
  protected readonly circuits = computed(() => {
    const sel = this.boiler.circuits();
    const hidden = this.boiler.hiddenCircuits();
    return CIRCUITS.filter((c) => (!sel.length || sel.includes(c.index)) && !hidden.includes(c.index));
  });

  // Pump runtime of yesterday and today per circuit index, refreshed every minute.
  private readonly runtimes = signal<Record<number, CircuitDay[]>>({});

  constructor() {
    this.loadRuntimes();
    const timer = setInterval(() => this.loadRuntimes(), 60_000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  private async loadRuntimes(): Promise<void> {
    try {
      const { circuits } = await this.boiler.circuitDays(2);
      this.runtimes.set(Object.fromEntries(circuits.map((c) => [c.circuit, c.days])));
    } catch {
      this.runtimes.set({}); // shown as "–"; connection errors already have a banner
    }
  }

  /** Pump runtime as text, e.g. "5,2 h"; "–" without data. */
  protected runtime(index: number, day: 'today' | 'yesterday'): string {
    const h = this.runtimes()[index]?.at(day === 'today' ? -1 : -2)?.hours;
    return h === undefined ? '–' : `${h.toLocaleString('de-DE')} h`;
  }

  /** Circuit card title: the boiler's own name (HKx11) if set, else the default. */
  protected circuitTitle(c: { index: number; title: string }): string {
    return this.boiler.circuitNames()[String(c.index)] || c.title;
  }

  /** Flow temperature, e.g. "34,5 °C"; empty without a sensor value. */
  protected flow(c: CircuitDef): string {
    const v = this.boiler.num(c.flowChannel);
    return v == null
      ? ''
      : `${v.toLocaleString('de-DE', { minimumFractionDigits: 1, maximumFractionDigits: 1 })} °C`;
  }

  /** Currently selected program of a circuit (HKx01), or null if unknown. */
  protected circuitProgram(index: number): number | null {
    const syn = CIRCUITS.find((c) => c.index === index)?.syn ?? '';
    const p = this.written()[syn] ?? this.boiler.circuitPrograms()[String(index)];
    return typeof p === 'number' ? p : null;
  }

  /** Room setpoints of a circuit (HKx04/HKx05), or null if unknown. */
  protected circuitSetpoint(index: number): CircuitSetpoint | null {
    return this.boiler.circuitSetpoints()[String(index)] ?? null;
  }

  /** Setpoint a program button selects, e.g. "21,5°" for HEIZEN; empty if none. */
  protected programTemp(index: number, program: number): string {
    const sp = this.circuitSetpoint(index);
    if (!sp) return '';
    if (program === 2) return fmtTemp(sp.day);
    if (program === 3 || program === 4) return fmtTemp(sp.night);
    return '';
  }

  /** The setpoint the circuit's current program applies, as text for the card. */
  protected effectiveSetpoint(index: number): string {
    const sp = this.circuitSetpoint(index);
    const p = this.circuitProgram(index);
    if (!sp || p == null) return '';
    switch (p) {
      case 0:
        return 'Aus (Frostschutz)';
      case 1:
        return `${fmtTemp(sp.day)} Tag / ${fmtTemp(sp.night)} Nacht · Zeitprogramm`;
      case 2:
        return `${fmtTemp(sp.day)}C (Tag)`;
      default:
        return `${fmtTemp(sp.night)}C (Nacht)`;
    }
  }

  // The synonym currently being written (disables its controls + shows a spinner).
  protected readonly busy = signal<string | null>(null);
  protected readonly showAll = signal(false);

  /** Live main program as text, e.g. "HEIZEN". */
  protected readonly programText = computed(() => this.boiler.text(PROGRAM_STATE_CHANNEL));

  /** What the boiler is doing right now, e.g. "Heizt mit 58 %". */
  protected readonly stateText = computed(() => {
    const state = this.boiler.text('Betrieb').trim().toUpperCase();
    const power = this.boiler.num('Leistung');
    if (state === 'STÖRUNG') return 'Störung';
    if (state === 'START') return 'Startet';
    if (state === 'ZÜNDUNG') return 'Zündet';
    if (state === 'NACHLAUF') return 'Läuft nach';
    if (power != null && power > 0) return `Heizt mit ${power.toFixed(0)} %`;
    if (this.release() === 1) return 'Gesperrt (Freigabe aus)';
    if (power === 0 || state === 'AUS' || state === 'FALSE') return 'Heizt gerade nicht';
    return state ? 'In Betrieb' : '';
  });

  /** Buffer charge and hot water for the status line; unconnected sensors are left out. */
  protected readonly supplies = computed(() => {
    const out: string[] = [];
    const charge = this.boiler.num('Pufferladung');
    if (charge != null) out.push(`Puffer ${charge.toFixed(0)} %`);
    const water = this.boiler.num('Warmwasser 0');
    if (water != null && water > -20 && water < 120) out.push(`Warmwasser ${water.toFixed(0)} °C`);
    return out;
  });

  // Values just written, by synonym. They stand in for the snapshot until it has caught up,
  // so the buttons react at once and undo knows the setting right before a change.
  private readonly written = signal<Record<string, number>>({});
  private readonly writtenTimers: Record<string, ReturnType<typeof setTimeout>> = {};

  private remember(syn: string, value: number): void {
    this.written.update((w) => ({ ...w, [syn]: value }));
    clearTimeout(this.writtenTimers[syn]);
    this.writtenTimers[syn] = setTimeout(
      () => this.written.update(({ [syn]: _, ...rest }) => rest),
      15_000,
    );
  }

  /** Kesselfreigabe K0010, -1 if unknown. */
  protected readonly release = computed(
    () => this.written()[RELEASE_SYN] ?? this.boiler.boilerRelease(),
  );

  /** The current main program: just written, else matched from the live program text. */
  protected readonly activeProgram = computed(() => {
    const w = this.written()[PROGRAM_SYN];
    return w === undefined
      ? matchMode(this.programText(), PROGRAMS)
      : PROGRAMS.find((m) => m.value === w);
  });

  // The "Heizkreis N" daqdata channel is a bool (circuit pump EIN/AUS), not a text
  // program state, so it reflects activity rather than the selected HK program.
  protected circuitActive(stateChannel: string): boolean {
    return this.boiler.channel(stateChannel)?.value === true;
  }

  protected tileValue(channel: string): string {
    const v = this.boiler.channel(channel)?.value;
    if (typeof v === 'boolean') return v ? 'EIN' : 'AUS';
    const n = this.boiler.num(channel);
    // Temperatures keep one decimal; larger counts (hours, etc.) show as whole numbers.
    if (n != null) return Math.abs(n) >= 100 || Number.isInteger(n) ? n.toFixed(0) : n.toFixed(1);
    const t = this.boiler.text(channel);
    return t || '–';
  }

  protected tileUnit(channel: string): string {
    return this.boiler.channel(channel)?.unit ?? '';
  }

  protected async setProgram(value: number): Promise<void> {
    const question = CONFIRM_PROGRAM[value];
    if (question && !(await this.confirm().ask(question))) return;
    await this.writeProgram(value, this.activeProgram()?.value);
  }

  private async writeProgram(value: number, previous?: number): Promise<void> {
    const text = `Betriebsmodus auf „${labelOf(PROGRAMS, value)}“ gestellt`;
    const undo =
      previous === undefined || previous === value || NO_UNDO_TO.includes(previous)
        ? undefined
        : () => this.writeProgram(previous);
    await this.write(PROGRAM_SYN, value, text, undo);
  }

  protected setCircuit(c: CircuitDef, value: number): Promise<boolean> {
    return this.writeCircuit(c, value, this.circuitProgram(c.index));
  }

  private writeCircuit(c: CircuitDef, value: number, previous: number | null): Promise<boolean> {
    const text = `${this.circuitTitle(c)} auf „${labelOf(HK_PROGRAMS, value)}“ gestellt`;
    const undo =
      previous === null || previous === value ? undefined : () => this.writeCircuit(c, previous, null);
    return this.write(c.syn, value, text, undo);
  }

  protected async setRelease(value: number): Promise<void> {
    const question = CONFIRM_RELEASE[value];
    if (question && !(await this.confirm().ask(question))) return;
    await this.writeRelease(value, this.release());
  }

  private writeRelease(value: number, previous: number): Promise<boolean> {
    const text = `Kesselfreigabe auf „${labelOf(RELEASE_MODES, value)}“ gestellt`;
    const undo = previous < 0 || previous === value ? undefined : () => this.writeRelease(previous, -1);
    return this.write(RELEASE_SYN, value, text, undo);
  }

  /** Requests a one-off hot-water reload (BKx06 = Ja). */
  protected async reloadDHW(syn: string): Promise<void> {
    await this.write(syn, 1, 'Warmwasser wird nachgeladen');
  }

  /** Writes a parameter and reports the result; undo is offered on success if given. */
  private async write(syn: string, value: number, done: string, undo?: () => void): Promise<boolean> {
    if (this.busy()) return false;
    if (!this.boiler.canWrite()) {
      this.toast.show('err', 'Schreibschutz aktiv – in den Einstellungen deaktivieren');
      return false;
    }
    this.busy.set(syn);
    this.toast.clear();
    try {
      const res = await this.boiler.setParam(syn, value);
      if (res.error) {
        this.toast.show('err', res.error);
        return false;
      }
      this.remember(syn, value);
      this.toast.show('ok', done, undo && { label: 'Rückgängig', run: undo });
      return true;
    } catch (e) {
      this.toast.show('err', errorText(e));
      return false;
    } finally {
      this.busy.set(null);
    }
  }

  protected toggleAll(): void {
    this.showAll.update((v) => !v);
  }

  protected formatValue(value: unknown, unit: string): string {
    if (typeof value === 'boolean') return value ? 'EIN' : 'AUS';
    if (typeof value === 'number') return `${value}${unit ? ' ' + unit : ''}`;
    return value == null || value === '' ? '–' : String(value);
  }
}

function labelOf(modes: ModeOption[], value: number): string {
  return modes.find((m) => m.value === value)?.label ?? String(value);
}

// Matches a live state ("HEIZEN", "Normal", "4", ...) to a mode option, case-insensitively
// and tolerant of abbreviations. Exact matches win, then the longest label, so that
// "ABSENKEN BIS" is not taken for "Absenken".
function matchMode(state: string, modes: ModeOption[]): ModeOption | undefined {
  const s = state.trim().toUpperCase();
  if (!s) return undefined;
  const labels = (m: ModeOption) => [m.label, m.alias ?? m.label].map((l) => l.toUpperCase());
  return (
    modes.find((m) => String(m.value) === s || labels(m).includes(s)) ??
    [...modes]
      .sort((a, b) => b.label.length - a.label.length)
      .find((m) => labels(m).some((l) => s.startsWith(l))) ??
    modes.find((m) => labels(m).some((l) => l.startsWith(s)))
  );
}

// Formats a setpoint the German way with a degree sign: 21.5 -> "21,5°".
function fmtTemp(v: number): string {
  return `${v.toLocaleString('de-DE', { maximumFractionDigits: 1 })}°`;
}
