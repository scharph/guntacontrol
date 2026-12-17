import { Component, computed, inject } from '@angular/core';
import { BoilerService } from '../core/api';

/** Mirrors the server's loxoneKey(): fold umlauts, drop non-alphanumerics. */
function loxKey(name: string): string {
  const folded = name
    .replace(/ä/g, 'ae')
    .replace(/ö/g, 'oe')
    .replace(/ü/g, 'ue')
    .replace(/Ä/g, 'Ae')
    .replace(/Ö/g, 'Oe')
    .replace(/Ü/g, 'Ue')
    .replace(/ß/g, 'ss');
  return Array.from(folded)
    .filter((c) => /[A-Za-z0-9]/.test(c))
    .join('');
}

interface Mode {
  value: number;
  label: string;
}

@Component({
  selector: 'app-loxone',
  templateUrl: './loxone.html',
  styleUrl: './loxone.scss',
})
export class LoxonePage {
  protected readonly boiler = inject(BoilerService);

  /** Server base the browser reached guntacontrol on, used in copy-ready URLs. */
  protected readonly host = location.host;

  protected readonly programModes: Mode[] = [
    { value: 0, label: 'AUS' },
    { value: 1, label: 'NORMAL (Uhrenprogramm)' },
    { value: 2, label: 'WARMWASSER' },
    { value: 3, label: 'HEIZEN' },
    { value: 4, label: 'ABSENKEN' },
    { value: 5, label: 'ABSENKEN BIS' },
    { value: 6, label: 'WW Nachladen' },
    { value: 7, label: 'ROSTREINIGUNG' },
    { value: 8, label: 'HANDBETRIEB' },
  ];

  protected readonly circuitModes: Mode[] = [
    { value: 0, label: 'AUS' },
    { value: 1, label: 'NORMAL (Uhrenprogramm)' },
    { value: 2, label: 'HEIZEN' },
    { value: 3, label: 'ABSENKEN' },
    { value: 4, label: 'ABSENKEN BIS' },
  ];

  /** Numeric codes the server adds for Betrieb (text only, -1 = unbekannt). */
  protected readonly betriebCodes: Mode[] = [
    { value: 0, label: 'AUS' },
    { value: 1, label: 'START' },
    { value: 2, label: 'ZÜNDUNG' },
    { value: 3, label: 'REGELUNG' },
    { value: 4, label: 'NACHLAUF' },
    { value: 5, label: 'STÖRUNG' },
  ];

  /**
   * Live channel keys (as Loxone would see them) from the current snapshot, plus the keys
   * the server derives (mirrors loxone.Lines): BetriebCode, ProgrammCode, and for
   * ProgammHK<n>/ProgrammHK<n> the alias ProgrammHK<n> and ProgrammHK<n>Code.
   */
  protected readonly channels = computed(() => {
    const vals = this.boiler.values().map((v) => ({ key: loxKey(v.name), name: v.name, unit: v.unit }));
    const present = new Set(vals.map((v) => v.key));
    const rows: { key: string; name: string; unit: string; code?: string }[] = [];
    const seen = new Set<string>();
    const push = (key: string, name: string, unit: string, code?: string) => {
      if (!seen.has(key)) {
        seen.add(key);
        rows.push({ key, name, unit, code });
      }
    };
    const derive = (key: string, name: string, code: string, unit = '') => {
      if (!present.has(key)) push(key, name, unit, code);
    };
    for (const c of vals) {
      if (!c.key) continue;
      push(c.key, c.name, c.unit);
      const hk = /^Progr?ammHK([0-8])$/.exec(c.key);
      if (c.key === 'Betrieb') {
        derive('BetriebCode', c.name + ' (Code)', 'betrieb');
      } else if (c.key === 'Programm') {
        derive('ProgrammCode', c.name + ' (Code, wie PR001)', 'programm');
      } else if (hk) {
        const canon = 'ProgrammHK' + hk[1];
        if (c.key !== canon) {
          if (present.has(canon)) continue;
          derive(canon, c.name + ' (Alias)', '', c.unit);
        }
        derive(canon + 'Code', c.name + ` (Code, wie HK${hk[1]}01)`, 'heizkreis');
      }
    }
    return rows;
  });

  /** Scrolls to a code legend; a plain #anchor would navigate away under <base href>. */
  protected showCodes(kind: string): void {
    document.getElementById('codes-' + kind)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }

  protected copy(text: string): void {
    navigator.clipboard?.writeText(text).catch(() => {});
  }
}
