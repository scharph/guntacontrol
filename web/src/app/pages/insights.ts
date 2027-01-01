import { afterNextRender, Component, computed, inject, Injector, signal } from '@angular/core';
import { DatePipe, DecimalPipe } from '@angular/common';
import { ActivatedRoute } from '@angular/router';
import { BoilerService } from '../core/api';
import { CircuitDays, CircuitRuns, DayInsight, Finding, HistSeries, Insights } from '../core/models';
import { CircuitDaysChart } from '../ui/circuit-days-chart';
import { CircuitTimeline } from '../ui/circuit-timeline';
import { ChartSeries, TimeChart } from '../ui/time-chart';

interface ChartDef {
  channel: string;
  label: string;
  color: string;
}

const CHART_POINTS: ChartDef[] = [
  { channel: 'Aussentemperatur', label: 'Außen', color: '#3b9ad9' },
  { channel: 'Kesseltemperatur', label: 'Kessel', color: '#e8743b' },
  { channel: 'Puffer oben', label: 'Puffer oben', color: '#e05b5b' },
  { channel: 'Puffer unten', label: 'Puffer unten', color: '#5b7fe0' },
];

const RANGES = [
  { key: '24 h', ms: 24 * 3600_000 },
  { key: '7 Tage', ms: 7 * 24 * 3600_000 },
  { key: '30 Tage', ms: 30 * 24 * 3600_000 },
];

@Component({
  selector: 'app-insights',
  imports: [TimeChart, CircuitTimeline, CircuitDaysChart, DecimalPipe, DatePipe],
  templateUrl: './insights.html',
  styleUrl: './insights.scss',
})
export class InsightsPage {
  private readonly boiler = inject(BoilerService);
  private readonly injector = inject(Injector);
  private readonly fragment = inject(ActivatedRoute).snapshot.fragment;

  protected readonly RANGES = RANGES;
  protected readonly days = signal(14);
  protected readonly rangeMs = signal(RANGES[0].ms);
  protected readonly loading = signal(false);
  protected readonly error = signal('');

  protected readonly data = signal<Insights | null>(null);
  protected readonly findings = signal<Finding[] | null>(null);
  protected readonly checkError = signal('');
  private readonly series = signal<HistSeries[]>([]);
  protected readonly circuitRuns = signal<CircuitRuns[]>([]);
  protected readonly circuitDays = signal<CircuitDays[]>([]);
  protected readonly circuitNames = this.boiler.circuitNames;
  protected readonly from = signal(0);
  protected readonly to = signal(0);

  protected readonly rows = computed(() => [...(this.data()?.days ?? [])].reverse());
  protected readonly hints = computed(() => this.data()?.hints ?? []);
  protected readonly summary = computed(() => this.data()?.summary ?? null);

  protected readonly RATING_LABEL: Record<string, string> = {
    good: 'gut: ≤ 5 Starts, ≥ 2 h pro Lauf',
    fair: 'mittel',
    poor: 'schlecht: > 10 Starts oder < 1 h pro Lauf',
  };

  /** Grade of the summary's starts/day and run length, same thresholds as per day. */
  protected readonly summaryRating = computed(() => {
    const s = this.summary();
    if (!s?.startsPerDay || !s.avgCycleMinutes) return '';
    const grade = (good: boolean, poor: boolean) => (poor ? 2 : good ? 0 : 1);
    const g = Math.max(
      grade(s.startsPerDay <= 5, s.startsPerDay > 10),
      grade(s.avgCycleMinutes >= 120, s.avgCycleMinutes < 60),
    );
    return ['good', 'fair', 'poor'][g];
  });
  protected readonly hasData = computed(() => (this.data()?.days ?? []).some((d) => d.coverage > 0));

  protected readonly chartSeries = computed<ChartSeries[]>(() =>
    CHART_POINTS.map((c) => {
      const s = this.series().find((x) => x.channel === c.channel);
      return {
        label: c.label,
        color: c.color,
        unit: '°C',
        points: s?.points ?? [],
      };
    }),
  );

  constructor() {
    this.open();
  }

  /** Loads everything; a link to a circuit (#hk1) then jumps to its daily runtime. */
  private async open(): Promise<void> {
    this.loadCheck();
    await Promise.all([this.loadInsights(), this.loadHistory()]);
    const id = this.fragment;
    if (!id?.startsWith('hk')) return;
    afterNextRender(
      () => (document.getElementById(id) ?? document.getElementById('circuit-days'))?.scrollIntoView(),
      { injector: this.injector },
    );
  }

  protected setDays(d: number): void {
    this.days.set(d);
    this.loadInsights();
  }

  protected setRange(ms: number): void {
    this.rangeMs.set(ms);
    this.loadHistory();
  }

  private async loadCheck(): Promise<void> {
    try {
      this.findings.set((await this.boiler.configCheck()).findings);
      this.checkError.set('');
    } catch {
      this.checkError.set('Konfigurations-Check konnte nicht geladen werden.');
    }
  }

  private async loadInsights(): Promise<void> {
    try {
      const days = this.days();
      const [insights, circuits] = await Promise.all([
        this.boiler.insights(days),
        this.boiler.circuitDays(days),
      ]);
      this.data.set(insights);
      this.circuitDays.set(circuits.circuits);
      this.error.set('');
    } catch {
      this.error.set('Auswertung konnte nicht geladen werden.');
    }
  }

  private async loadHistory(): Promise<void> {
    const to = Date.now();
    const from = to - this.rangeMs();
    this.from.set(from);
    this.to.set(to);
    this.loading.set(true);
    try {
      const [res, runs] = await Promise.all([
        this.boiler.history(
          CHART_POINTS.map((c) => c.channel),
          from,
          to,
        ),
        this.boiler.circuitRuns(from, to),
      ]);
      this.series.set(res.series);
      this.circuitRuns.set(runs.circuits);
      this.error.set('');
    } catch {
      this.error.set('Verlaufsdaten konnten nicht geladen werden.');
    } finally {
      this.loading.set(false);
    }
  }

  protected day(date: string): string {
    const d = new Date(date + 'T00:00:00');
    return d.toLocaleDateString('de-DE', { weekday: 'short', day: '2-digit', month: '2-digit' });
  }

  protected opt(v: number | undefined, suffix = ''): string {
    return v === undefined ? '–' : `${Math.round(v * 10) / 10}${suffix}`;
  }

  protected thin(d: DayInsight): boolean {
    return d.coverage < 0.5;
  }
}
