import { Component, computed, inject } from '@angular/core';
import { BoilerService } from '../core/api';

/** Mirrors the server's loxone.Key() (raw key): fold umlauts, drop non-alphanumerics.
 *  Display fallback for servers without loxoneKeys. */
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

/** One row of the key table; `codes` holds the legend of a numeric *Code key. */
interface KeyRow {
  key: string;
  name: string;
  unit: string;
  codes?: string;
  /** Left out of /loxone/status and UDP (derived keys follow their source). */
  hidden?: boolean;
  /** Probably not connected: reads a placeholder, or an ambiguous flow value. */
  suspect?: 'placeholder' | 'candidate';
}

/** Mirrors internal/loxone/codes.go: stable codes, -1 for unknown values. */
const BETRIEB_CODES = '0 AUS · 1 START · 2 ZÜNDUNG · 3 REGELUNG · 4 NACHLAUF · 5 STÖRUNG';
const PROGRAM_CODES =
  '0 AUS · 1 NORMAL · 2 WARMWASSER · 3 HEIZEN · 4 ABSENKEN · 5 ABSENKEN BIS · ' +
  '6 WW Nachladen/WW Nachlauf · 7 ROSTREINIGUNG · 8 HANDBETRIEB';
const CIRCUIT_CODES = '0 AUS · 1 NORMAL · 2 HEIZEN · 3 ABSENKEN · 4 ABSENKEN BIS';
const UNKNOWN_CODE = ' · -1 unbekannt';
const STOERUNG_AKTIV_CODES = '0 keine Störung · 1 Störung';
const STOERUNG_CODES = '0 keine Störung · <n> Fehlercode aus dem Text · -1 Störung ohne Code';

/**
 * Adds the keys the server derives (see loxone.Entries): the ProgrammHK<n> alias of the
 * device's misspelled ProgammHK<n>, BetriebCode / ProgrammCode / ProgrammHK<n>Code and
 * StoerungAktiv / StoerungCode for present channels, never duplicating an existing key.
 */
function withDerivedKeys(rows: KeyRow[]): KeyRow[] {
  const out = [...rows];
  const byKey = new Map(rows.map((r) => [r.key, r] as const));
  const add = (row: KeyRow) => {
    if (!byKey.has(row.key)) {
      byKey.set(row.key, row);
      out.push(row);
    }
  };
  // Source channels by raw key, like the server (row keys may be renamed).
  const original = new Map(rows.map((r) => [loxKey(r.name), r] as const));
  const present = (...keys: string[]) =>
    keys.map((k) => original.get(k)).filter((r): r is KeyRow => !!r);
  for (let n = 0; n <= 8; n++) {
    const typo = original.get(`ProgammHK${n}`);
    if (typo)
      add({
        key: `ProgrammHK${n}`,
        name: `${typo.name} (Alias)`,
        unit: typo.unit,
        hidden: typo.hidden,
      });
  }
  const betrieb = original.get('Betrieb');
  if (betrieb)
    add({
      key: 'BetriebCode',
      name: `${betrieb.name} (Code)`,
      unit: '',
      codes: BETRIEB_CODES + UNKNOWN_CODE,
      hidden: betrieb.hidden,
    });
  const program = original.get('Programm');
  if (program)
    add({
      key: 'ProgrammCode',
      name: `${program.name} (Code)`,
      unit: '',
      codes: PROGRAM_CODES + UNKNOWN_CODE,
      hidden: program.hidden,
    });
  for (let n = 0; n <= 8; n++) {
    // Like the server: the first visible source channel wins.
    const srcs = present(`ProgrammHK${n}`, `ProgammHK${n}`);
    const src = srcs.find((r) => !r.hidden) ?? srcs[0];
    if (src)
      add({
        key: `ProgrammHK${n}Code`,
        name: `${src.name} (Code)`,
        unit: '',
        codes: CIRCUIT_CODES + UNKNOWN_CODE,
        hidden: src.hidden,
      });
  }
  const faults = present('Stoerung0', 'Stoerung1');
  if (faults.length) {
    const hidden = faults.every((r) => r.hidden);
    add({
      key: 'StoerungAktiv',
      name: 'Störung aktiv',
      unit: '',
      codes: STOERUNG_AKTIV_CODES,
      hidden,
    });
    add({ key: 'StoerungCode', name: 'Störung (Code)', unit: '', codes: STOERUNG_CODES, hidden });
  }
  return out;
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

  /** Live channel keys (as Loxone would see them) from the current snapshot, plus the
   *  derived aliases and numeric codes. Keys are unique, so they serve as row ids. */
  protected readonly channels = computed(() => {
    const hidden = new Set(this.boiler.loxoneHidden());
    const keys = this.boiler.loxoneKeys();
    const placeholders = new Set(this.boiler.loxonePlaceholders());
    const candidates = new Set(this.boiler.loxoneHideCandidates());
    const seen = new Set<string>();
    const rows = this.boiler
      .values()
      .map(
        (v): KeyRow => ({
          key: keys[v.name] ?? loxKey(v.name),
          name: v.name,
          unit: v.unit,
          hidden: hidden.has(v.name),
          suspect: placeholders.has(v.name)
            ? 'placeholder'
            : candidates.has(v.name)
              ? 'candidate'
              : undefined,
        }),
      )
      .filter((c) => {
        if (!c.key || seen.has(c.key)) return false;
        seen.add(c.key);
        return true;
      });
    return withDerivedKeys(rows);
  });

  /** Number of channels left out of the Loxone output. */
  protected readonly hiddenCount = computed(() => this.channels().filter((c) => c.hidden).length);

  /** Loxone keys of the channels that look like placeholders, for the hint. */
  protected readonly placeholderKeys = computed(() =>
    this.channels()
      .filter((c) => c.suspect === 'placeholder')
      .map((c) => c.key),
  );

  /** Loxone keys of the ambiguous channels, as a ready-to-copy loxone.hide list. */
  protected readonly candidateKeys = computed(() =>
    this.channels()
      .filter((c) => c.suspect === 'candidate')
      .map((c) => c.key),
  );

  protected copy(text: string): void {
    navigator.clipboard?.writeText(text).catch(() => {});
  }
}
