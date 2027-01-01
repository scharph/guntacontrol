# guntacontrol

Lokale Überwachung und Steuerung einer **Guntamatic Biostar Flex** über deren
offene HTTP-Schnittstelle – ein kleiner Go-Server mit eingebettetem Angular-Web-UI,
Prometheus-Metriken, SQLite-Verlauf, Loxone-Anbindung und Audit-Log.

## Features

- **Dashboard** (Angular 22, zoneless/signals) – Live-Werte, Betriebsmodus und
  Heizkreis-Programme schalten, mit Schreibschutz.
- **Zeiten** – Anzeige der Uhrenprogramme (read-only; am Kessel-Bedienteil einstellbar).
- **Heizkurve** – je Heizkreis Steilheit/Parallelverschiebung/Vorlaufgrenzen plus gemessene
  Außen-↔-Vorlauf-Punktwolke (read-only).
- **Auswertung** – Verlaufsdiagramme, Heizkreis-Laufzeiten (Pumpen-Zeitleiste und Stunden
  pro Tag) und Tagesstatistiken aus einer SQLite-Historie.
- **Parameter** – Nur-Lese-Übersicht aller `par.cgi`-Parameter mit Wert und Grenzen.
- **Loxone** – Klartext-HTTP-Endpunkte und optionaler UDP-Push (siehe [`loxone.md`](loxone.md)).
- **Protokoll** – Audit-Log aller Änderungen (wer/wann/was/Ergebnis), in SQLite.
- **Metriken** – `/metrics` im Prometheus-Format.

Das Web-UI ist ins Binary eingebettet; Verlauf und Audit-Log liegen in einer
SQLite-Datei. Alle Logs gehen nach stdout.

## Schnellstart (Docker)

```bash
mkdir -p data
cp guntacontrol.example.yaml data/guntacontrol.yaml   # Host + writeKey eintragen
docker compose up -d --build
# -> http://localhost:8080
```

Steuerung aktivieren: in `data/guntacontrol.yaml` `allowWrite: true` setzen
(der Schreibschutz lässt sich dann im UI unter ⚙ ausschalten).

## Ohne Docker

```bash
cd web && npx ng build && cd ..            # UI bauen (wird eingebettet)
go build -o guntacontrol ./cmd/guntacontrol
cp guntacontrol.example.yaml guntacontrol.yaml   # anpassen
./guntacontrol                              # liest ./guntacontrol.yaml
```

`go vet ./...` und `go test ./...` laufen auch ohne gebautes UI: ein Platzhalter in
`web/dist/web/browser/` hält `go:embed` zufrieden. Ein so gebautes Binary liefert
dann aber kein Web-UI aus.

Details zum Web-UI in [`web/README.md`](web/README.md), zur Loxone-Anbindung in
[`loxone.md`](loxone.md).

## Konfiguration (YAML)

Alle Einstellungen stehen in `guntacontrol.yaml` (Vorlage: `guntacontrol.example.yaml`);
es gibt keine Einzel-Flags mehr. Nur `--config <datei>`, `--data <verzeichnis>` und
`--version` existieren noch als Kommandozeilen-Optionen.

| Schlüssel | Default | Zweck |
|-----------|---------|-------|
| `listen` | `:8080` | Listen-Adresse |
| `dataDir` | `data` | SQLite-Verzeichnis (Verlauf + Audit) |
| `device.host` | `192.168.0.69` | Kessel-IP |
| `device.key` | – | Lese-Key (bei der Flex optional, meist leer) |
| `device.writeKey` | – | Key zum Steuern |
| `device.timeoutSeconds` | `8` | Timeout je Anfrage an den Kessel |
| `pollSeconds` | `10` | Poll-Intervall (min. 5) |
| `retentionDays` | `35` | Aufbewahrung der Verlaufsdaten |
| `allowWrite` | `false` | Steuern überhaupt erlauben |
| `readOnly` | `true` | Schreibschutz (im UI umschaltbar, wird zurückgeschrieben) |
| `overview.circuits` | aktive | welche Heizkreise (HK0–HK8) gezeigt werden; leer = nur aktive (konfigurierte, `HPx02 ≠ Kein`) |
| `overview.hideCircuits` | `[6, 7]` | Heizkreise, die nur in der Übersicht fehlen (Auswertung, Heizkurve und Zeiten zeigen sie weiter); `[]` = keinen ausblenden; ohne Wirkung, wenn `overview.circuits` gesetzt ist |
| `loxone.udp` | – | UDP-Push an einen Loxone Miniserver (`host:port`) |
| `loxone.hide` | `[]` | Kanäle (Schlüssel oder Name), die in `/loxone/status` und im UDP-Push fehlen |
| `loxone.hideUnconnected` | `true` | Platzhalterwerte nicht angeschlossener Fühler (z. B. `Puffermitte=120`) ausblenden, auch in `/loxone/template` (früher Default `false`; zum Weitersenden `hideUnconnected: false` setzen) |
| `loxone.legacyKeys` | `false` | umbenannte Schlüssel (z. B. `PWarmwasser0` → `PumpeWW0`) übergangsweise zusätzlich unter dem alten Namen senden (riskant, siehe [`loxone.md`](loxone.md)) |
| `loxone.maxAgeSeconds` | 3× `pollSeconds` | Datenalter, ab dem Loxone `online=0` erhält (min. `pollSeconds` + `device.timeoutSeconds`) |
| `counters.heatKWh` | `0` | Startwert des laufenden Wärmezählers `WaermeGesamt` (kWh), z. B. Stand eines Wärmemengenzählers |
| `counters.pelletsKg` | `0` | Startwert `PelletsGesamt` (kg) |
| `counters.starts` | `0` | Startwert `StartsGesamt` (Brennerstarts) |
| `counters.runtimeHours` | `0` | Startwert `LaufzeitGesamt` (h) |
| `counters.backfill` | `false` | bei leerer Tabelle `counters` die Zähler einmalig beim Start aus dem vorhandenen Verlauf nachrechnen statt bei 0 zu beginnen |

Die `counters.*`-Werte werden nur beim Start gelesen, dürfen nicht negativ sein und
werden zum selbst gezählten Stand addiert (Details und Zurücksetzen in
[`loxone.md`](loxone.md)).

Der Schlüssel wird nie im Repo gespeichert: `guntacontrol.yaml` ist gitignored.
Alternativ füllt die Umgebungsvariable `GUNTAMATIC_WRITE_KEY` den Key, falls
`device.writeKey` leer bleibt (siehe `.env.example`).
