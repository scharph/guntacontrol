# guntacontrol – Loxone-Anbindung

Anleitung, um die Guntamatic Biostar Flex über den **guntacontrol**-Server
(`guntamatic.exe`) mit einem **Loxone Miniserver** zu überwachen und zu steuern.

Loxone spricht am einfachsten reines HTTP mit Klartext-Antworten – deshalb bietet der
Server eine eigene `/loxone/...`-Schnittstelle (kein JSON, kein POST nötig) sowie
optional einen UDP-Push.

> Ersetze in allen Beispielen `<SERVER>` durch IP:Port des guntacontrol-Servers
> (z. B. `192.168.0.50:8080`) und `<MINISERVER>` durch die IP des Miniservers.

---

## 1. Server konfigurieren

Alles steht in `guntacontrol.yaml` (Vorlage: `guntacontrol.example.yaml`); Start dann
einfach mit `guntacontrol` (oder per Docker Compose, siehe `README`/`docker-compose.yml`).

```yaml
device:
  host: <KESSEL-IP>
  writeKey: <KEY>        # nötig zum Schalten
allowWrite: true         # ohne das sind alle Schreibbefehle gesperrt
loxone:
  udp: <MINISERVER>:7000 # optionaler UDP-Push (siehe 3); weglassen = nur HTTP-Polling
  maxAgeSeconds: 0       # ab diesem Datenalter online=0; 0 = 3× pollSeconds
```

Das Web-UI ist ins Programm eingebettet; Verlauf und Audit-Log liegen in der
SQLite-DB im `dataDir` (`guntacontrol.db`).

Zusätzlich muss der **Schreibschutz** aus sein (in der Web-App unter ⚙ → Sicherheit;
`readOnly` in der Konfiguration). Bei aktivem Schreibschutz liefert jeder
Schreibbefehl `ERR: Schreibschutz aktiv`.

---

## 2. Werte lesen – Virtueller HTTP Eingang

Der Endpoint `/loxone/status` liefert alle Kanäle als `Schlüssel=Wert`-Zeilen:

```
online=1
age=4
updated=1792589360
readonly=0
Aussentemperatur=18.4
Kesseltemperatur=72.3
Pufferoben=55.1
Leistung=45
...
```

Bool-Werte kommen als `1`/`0`. Die **vollständige, aktuelle Schlüsselliste** zeigt der
Server jederzeit unter `http://<SERVER>/loxone` an.

### Einrichtung in Loxone Config

1. Peripherie → **Virtueller HTTP Eingang** anlegen.
   - **Adresse:** `http://<SERVER>/loxone/status`
   - **Zyklisches Auslesen:** z. B. alle 30 s (oder passend zum Poll-Intervall).
2. Pro gewünschtem Wert einen **Virtuellen HTTP Eingang Befehl** hinzufügen:
   - **Befehlserkennung (Werterkennung):** der Schlüssel **mit** `=`, z. B.
     `Kesseltemperatur=`
   - Als Zahl parsen (Komma/Dezimalpunkt: der Server liefert `.`).

Ein einziges Auslesen füllt so beliebig viele Eingänge – effizient.

> **Alternative – ein Wert pro URL** (ohne Werterkennung):
> `http://<SERVER>/loxone/get?name=Kesseltemperatur` liefert nur die nackte Zahl
> `72.3`. Praktisch, wenn du nur wenige Werte brauchst. Abfragbar ist jeder Schlüssel
> aus `/loxone/status` (auch `online`, `age`, `updated`, `readonly` und ausgeblendete
> Kanäle) sowie der Kanalname selbst, Groß-/Kleinschreibung egal.

### Numerische Codes für Betrieb und Programme

Loxone kann per Befehlserkennung `Schlüssel=\v` nur **Zahlen** lesen. Die Textkanäle
`Betrieb`, `Programm` und `ProgammHK<n>` (Heizkreis-Programme) erhalten deshalb
zusätzlich eine numerische Variante. Die Textzeilen bleiben unverändert erhalten:

```
Betrieb=REGELUNG
BetriebCode=3
Programm=NORMAL
ProgrammCode=1
ProgammHK4=HEIZEN
ProgrammHK4=HEIZEN
ProgrammHK4Code=2
ProgammHK0=0
ProgrammHK0=0
ProgrammHK0Code=0
```

**`BetriebCode`** (aus `Betrieb`):

| Code | Betrieb |
|------|---------|
| 0 | AUS |
| 1 | START |
| 2 | ZÜNDUNG |
| 3 | REGELUNG |
| 4 | NACHLAUF |
| 5 | STÖRUNG |

Die Codes bleiben stabil; künftig bestätigte Zustände erhalten Nummern ab 6.

**`ProgrammCode`** (aus `Programm`) – dieselben Werte wie beim Schreiben mit `PR001`:

| Code | Programm |
|------|----------|
| 0 | AUS |
| 1 | NORMAL |
| 2 | WARMWASSER |
| 3 | HEIZEN |
| 4 | ABSENKEN |
| 5 | ABSENKEN BIS |
| 6 | WW Nachladen / WW Nachlauf |
| 7 | ROSTREINIGUNG |
| 8 | HANDBETRIEB |

**`ProgrammHK<n>Code`** (aus `ProgammHK<n>`/`ProgrammHK<n>`, n = 0…8) – dieselben
Werte wie beim Schreiben mit `HK001`/`HK101`/…:

| Code | Heizkreis-Programm |
|------|--------------------|
| 0 | AUS |
| 1 | NORMAL |
| 2 | HEIZEN |
| 3 | ABSENKEN |
| 4 | ABSENKEN BIS |

Achtung: `HEIZEN` ist beim Hauptprogramm `3`, beim Heizkreis `2`.

- **`-1`** = unbekannter oder ungültiger Wert (unbekannter Text, leer, Bruchzahl oder
  außerhalb des Bereichs). Der Server protokolliert dann Kanal und Rohwert im Log.
- Texte werden ohne Beachtung von Groß-/Kleinschreibung und äußeren Leerzeichen
  verglichen. Bei den Programmen zählen auch ganze Zahlen bzw. Zahlentexte im
  Bereich (z. B. `ProgammHK0=0` → `ProgrammHK0Code=0`).
- **Alias:** Der Kessel liefert die Heizkreis-Programme mit Tippfehler als
  `ProgammHK<n>`. Zusätzlich gibt es den korrekt geschriebenen Schlüssel
  `ProgrammHK<n>` mit demselben Wert. Liefert der Kessel beide Schreibweisen, zählt
  für den Code `ProgrammHK<n>`.
- Codes und Aliase gibt es nur für vorhandene Kanäle; bestehende Schlüssel werden
  nie verdoppelt.

Die Codes stehen überall zur Verfügung: in `/loxone/status`, einzeln über
`/loxone/get?name=ProgrammCode` (liefert nur die Zahl, auch `-1`) und im UDP-Push
(Abschnitt 3). Beispiel für einen Eingangsbefehl:

- **Befehlserkennung:** `ProgrammHK4Code=\v`
- In der Logik mit dem gewünschten Modus vergleichen und `/loxone/set?syn=HK401&value=<v>`
  nur bei Abweichung senden.

### Störung als Zahl

`Stoerung0` / `Stoerung1` liefern den Störungstext des Kessels (leer, wenn keine
Störung ansteht). Sie bleiben unverändert (z. B. für einen Virtuellen Text-Eingang oder
Logging); zusätzlich gibt es:

```
Stoerung0=F 123 Zündung fehlgeschlagen
Stoerung1=
StoerungAktiv=1
StoerungCode=123
```

- **`StoerungAktiv`** = `1`, sobald `Stoerung0` oder `Stoerung1` nicht leer ist, sonst `0`
  (ein Wert `0` zählt ebenfalls als keine Störung).
- **`StoerungCode`** = erste Zahl im Störungstext (`Stoerung0` zuerst, z. B.
  „F 123 …“ → `123`; hat der erste Text keine Zahl, zählt der zweite), `0` ohne
  Störung, `-1` bei Störung ohne erkennbaren Code.

Beispiel: Benachrichtigung „Guntamatic Störung“ mit Befehlserkennung
`StoerungAktiv=\v` als Auslöser.

### Laufende Zähler (Wärme, Pellets, Starts, Laufzeit)

guntacontrol zählt selbst vier monoton steigende Stände mit. Sie liegen in der
SQLite-DB (Tabelle `counters`) und überstehen einen Neustart:

```
WaermeGesamt=12345.6
PelletsGesamt=2571.3
StartsGesamt=4012
LaufzeitGesamt=6012.48
```

| Schlüssel | Einheit | Bedeutung |
|-----------|---------|-----------|
| `WaermeGesamt` | kWh | erzeugte Wärme (Leistung % × `pellets.nominalKW`), auf 0,1 gerundet |
| `PelletsGesamt` | kg | geschätzter Pelletverbrauch (wie auf der Auswertungs-Seite), auf 0,1 gerundet |
| `StartsGesamt` | – | Brennerstarts (Wechsel von `Leistung` 0 auf > 0) |
| `LaufzeitGesamt` | h | von guntacontrol gemessene Brennerlaufzeit (`Leistung` > 0), auf 0,01 gerundet – unabhängig vom Kesselkanal `Betriebszeit` |

- Gezählt wird ab dem ersten Start dieser Version. Fehlen Daten (Server aus, Kessel
  nicht erreichbar), wird je Lücke höchstens das Zeitfenster eines Polls
  (3× `pollSeconds` + 1 min) verbucht, nichts geschätzt.
- **Nachrechnen aus dem Verlauf (`counters.backfill: true`):** Ist die Tabelle
  `counters` beim Start leer, rechnet guntacontrol die Zähler einmalig aus dem
  vorhandenen Verlauf nach – genau wie beim laufenden Zählen (gleiche Lückenregel) –,
  bevor gepollt wird. Loxone sieht also schon beim ersten Wert den nachgerechneten
  Stand. Grundlage sind nur die Messwerte, die noch in der DB liegen
  (`retentionDays`, Standard 35 Tage). Sind schon Zählerzeilen vorhanden, passiert
  nichts. Ohne `backfill` beginnen die Zähler bei leerer Tabelle mit dem Start bei 0.
  Seit wann gezählt wird (ältester berücksichtigter Messwert bzw. erster Start),
  zeigt die Auswertungs-Seite. Bestehende Installation nachrechnen: Server stoppen,
  `sqlite3 data/guntacontrol.db "DELETE FROM counters;"`, `backfill: true` setzen,
  starten.
- **Startwert:** Der Block `counters:` in der Konfiguration wird zum gezählten Stand
  addiert (z. B. Stand eines Wärmemengenzählers oder bisher verbrauchte Pellets).
  Er wird nur beim Start gelesen und nie in die DB geschrieben. Auch mit `backfill`
  wird er addiert – dann also nur den Stand von **vor** dem gespeicherten Verlauf
  eintragen, sonst zählt dieser Zeitraum doppelt:

  ```yaml
  counters:
    heatKWh: 12000      # Startwert Wärme
    pelletsKg: 2500     # bisher verbrauchte Pellets
    starts: 4000        # bisherige Brennerstarts
    runtimeHours: 6000  # bisherige Laufzeit
  ```

- Verfügbar in `/loxone/status`, `/loxone/get?name=WaermeGesamt`, in der Vorlage
  `/loxone/template` (Kommentar „Zähler“, Wertebereich 0 … 1000000000) und in
  `/metrics` als Prometheus-`counter` (`guntamatic_heat_total_kwh`,
  `guntamatic_pellets_total_kg`, `guntamatic_burner_starts_total`,
  `guntamatic_runtime_total_hours`) sowie im UDP-Push (Abschnitt 3).
- Beispiel Zählerbaustein: Eingangsbefehl mit Befehlserkennung `WaermeGesamt=\v`,
  im Baustein **Zähler** (bzw. Energiezähler) als Zählerstand `Mr = WaermeGesamt`.
  Tages-, Monats- und Jahreswerte bildet Loxone daraus selbst.
- **Zurücksetzen** geht nicht über die API oder das Web-UI. Entweder den Startwert in
  `counters:` anpassen und neu starten, oder bei gestopptem Server die Zeilen in der
  DB löschen (fehlende Zeilen zählen als 0):

  ```bash
  sqlite3 data/guntacontrol.db "DELETE FROM counters;"                       # alle
  sqlite3 data/guntacontrol.db "DELETE FROM counters WHERE name='heat_kwh';" # nur Wärme
  ```

  Zeilen: `heat_kwh`, `pellets_kg`, `starts`, `runtime_s` (Laufzeit in Sekunden)
  und `since` (Beginn der Zählung, Unix-Millisekunden; wird beim Start mit leerer
  Tabelle gesetzt, siehe `backfill`).
  Ein Zähler, der in Loxone zurückspringt, kann dort Statistiken verfälschen.

---

### Erreichbarkeit: `online` und `age`

- `age` = Sekunden seit dem letzten **erfolgreichen** Poll (`-1`, solange noch keiner
  geklappt hat).
- `online=1` nur, wenn der letzte Poll fehlerfrei war **und** `age` höchstens
  `loxone.maxAgeSeconds` beträgt (Default: 3× `pollSeconds`, mindestens
  `pollSeconds` + `device.timeoutSeconds`). Hängt der Poller und
  frieren die Werte ein, fällt `online` damit auf `0`.

Beispiel: Benachrichtigung „Kessel nicht erreichbar“ mit Befehlserkennung `online=\v`
und Auslösung bei `0`.

### Eindeutige Schlüssel (Breaking Change: `PWarmwasser<n>` → `PumpeWW<n>`)

Loxone sucht die Befehlserkennung `Schlüssel=\v` als **erstes Vorkommen** im Text –
ohne Zeilenanfang. Endet ein Schlüssel auf einen anderen, entscheidet die
Zeilenreihenfolge, welchen Wert Loxone liest: `Warmwasser0=` steckt auch in
`PWarmwasser0=`; stand die Pumpe vor der Temperatur, las der Eingang `Warmwasser0` den
Pumpenzustand.

Deshalb sind alle Schlüssel einer Ausgabe (`online`, `age`, `updated`, `readonly`,
Kanäle, abgeleitete Codes, Auswertung/Zähler) jetzt so gewählt, dass keiner auf einen
anderen endet:

- **Feste Umbenennung:** `PWarmwasser0` / `PWarmwasser1` / `PWarmwasser2` (WW-Pumpen)
  heißen jetzt `PumpeWW0` / `PumpeWW1` / `PumpeWW2`.
- **Allgemeine Regel:** Endet ein Schlüssel trotzdem auf einen anderen, bekommt der
  **längere** ein `X` angehängt (notfalls mehrere), z. B. `Foo1` und `PFoo1` →
  `Foo1` und `PFoo1X`. Das gilt auch gegenüber `online`/`age`/…: die Auswertung
  `Pellets7Tage` endet auf `age` und heißt deshalb `Pellets7TageX`. Der Server
  protokolliert jede solche Umbenennung einmal.
- Die Schlüssel hängen nicht von `loxone.hide` ab: ein ausgeblendeter Kanal ändert die
  Schlüssel der übrigen nicht.

**Migration:** In Loxone Config die Befehlserkennung der betroffenen Eingänge anpassen
(`PWarmwasser0=` → `PumpeWW0=`, `Pellets7Tage=` → `Pellets7TageX=`) oder die Vorlage
neu laden. Die aktuellen Schlüssel zeigen `http://<SERVER>/loxone` und die Web-UI.
`/loxone/get?name=` versteht weiterhin die alten Namen (`PWarmwasser0`, `PFoo1`),
ebenso die neuen und den Kanalnamen; `loxone.hide` akzeptiert alte und neue Schlüssel.

**Übergangsweise** schickt `loxone.legacyKeys: true` jeden umbenannten Schlüssel
zusätzlich unter dem alten Namen in `/loxone/status` und im UDP-Push – direkt hinter
der Zeile, auf deren Schlüssel er endet (`PWarmwasser0=` direkt nach `Warmwasser0=`,
im selben UDP-Paket). Vorlage, `/loxone` und Web-UI zeigen nur die neuen Schlüssel.

```yaml
loxone:
  legacyKeys: true   # nur für die Umstellung, danach entfernen
```

> **Risiko:** Mit `legacyKeys` endet wieder ein Schlüssel auf einen anderen; richtig
> gelesen wird nur dank der Reihenfolge. Der Server warnt beim Start. Nach der
> Umstellung in Loxone wieder ausschalten.

---

## 3. Werte lesen – Virtueller UDP Eingang (Push, empfohlen bei vielen Werten)

Mit `loxone.udp: <MINISERVER>:7000` schickt der Server bei **jedem Poll** dieselben
`Schlüssel=Wert`-Zeilen wie `/loxone/status` als UDP-Datagramme an den Miniserver –
inklusive `updated`, `readonly`, der Auswertungs-Kennzahlen (`PelletsHeute`, …) und der
laufenden Zähler (`WaermeGesamt`, …). Kein Polling nötig, geringere Last.

### Einrichtung in Loxone Config

1. Peripherie → **Virtueller UDP Eingang** anlegen.
   - **Empfangsport:** `7000` (muss zum `loxone.udp`-Port passen).
2. Pro Wert einen **Befehl** mit Befehlserkennung `Schlüssel=` anlegen – genau wie
   beim HTTP-Eingang (Abschnitt 2).

`online` und `age` werden wie beim HTTP-Eingang berechnet. Schlägt ein Poll fehl,
sendet der Server sofort alle Zeilen außer den Kanälen (`online=0`, `age`, `updated`,
`readonly`, Kennzahlen, Zähler). Bleiben erfolgreiche Polls länger als
`loxone.maxAgeSeconds` aus, sendet er je Poll-Intervall nur `online=0` /
`age=<Sekunden>`, damit Loxone eingefrorene Daten erkennt.

Die Daten werden auf Pakete < 1200 Byte aufgeteilt, ohne eine `Schlüssel=Wert`-Zeile
zu zerreißen.

### Nicht angeschlossene Fühler ausblenden

Nicht angeschlossene Fühler/Heizkreise meldet der Kessel mit Platzhalterwerten
(z. B. `Puffermitte=120`, `Warmwasser2=-20`, `PufferT5=-100`, `RaumtempHK6=-9`). Damit
sie nicht als Messwerte in Loxone landen, fehlen sie standardmäßig in `/loxone/status`,
im UDP-Push und in der Vorlage `/loxone/template` (`hideUnconnected` ist standardmäßig
`true`; ältere Versionen hatten `false`). Weitere Kanäle lassen sich gezielt
ausblenden:

```yaml
loxone:
  hide: [Puffermitte, Warmwasser1, VorlaufIst8]  # Schlüssel oder Kanalname
  hideUnconnected: true  # Platzhalter (Puffer/Warmwasser/Vorlauf 120, -20, -100 °C; Raumtemp -9 °C)
```

Mehrdeutige Werte (z. B. `VorlaufIst…=67`) erkennt `hideUnconnected` nicht – solche Kanäle
in `hide` eintragen. Die Web-UI (Loxone → Kanal-Schlüssel) markiert ausgeblendete Kanäle,
weist auf Platzhalter hin, wenn `hideUnconnected: false` gesetzt ist, und schlägt
Vorlauf-Kanäle mit gleichem Wert in mehreren Heizkreisen als Kandidaten für `hide` vor.
`/loxone/get` liefert weiterhin jeden Kanal.

---

## 4. Steuern – Virtueller Ausgang

Schreiben geht per einfachem GET auf `/loxone/set`:

```
http://<SERVER>/loxone/set?syn=<SYNONYM>&value=<WERT>
```

Antwort: `OK` / Bestätigungstext oder `ERR: ...`.

### Einrichtung in Loxone Config

1. Peripherie → **Virtueller Ausgang** anlegen, **Adresse:** `http://<SERVER>`
2. **Virtueller Ausgang Befehl** hinzufügen:
   - **Befehl bei EIN:** `/loxone/set?syn=PR001&value=3`  (fester Wert), **oder**
   - mit Platzhalter für analoge Werte: `/loxone/set?syn=PR001&value=<v>`
     (Loxone ersetzt `<v>` durch den Ausgangswert)
   - **HTTP-Methode:** GET

### Schaltbare Parameter (Synonyme)

**`PR001` – Betriebsmodus (Reglerprogramm):**

| Wert | Bedeutung |
|------|-----------|
| 0 | AUS |
| 1 | NORMAL (nach Uhrenprogramm) |
| 2 | WARMWASSER |
| 3 | HEIZEN |
| 4 | ABSENKEN |
| 5 | ABSENKEN BIS |
| 6 | WW Nachladen |
| 7 | ROSTREINIGUNG |
| 8 | HANDBETRIEB |

**`HK001` / `HK101` / `HK201` – Heizkreis 0 / 1 / 2:**

| Wert | Bedeutung |
|------|-----------|
| 0 | AUS |
| 1 | NORMAL (nach Uhrenprogramm) |
| 2 | HEIZEN |
| 3 | ABSENKEN |
| 4 | ABSENKEN BIS |

**Weitere:** `BK006`/`BK106`/`BK206` = Warmwasser-Nachladung (`value=1`),
`ZK006`/… = Zusatz-Warmwasser-Nachladung (`value=1`).

> Die **Heizzeiten (Uhrenprogramme) selbst** sind über diese Schnittstelle
> **nicht** änderbar (Gerätegrenze) – nur die Modus-Umschaltung. Mit
> `HK001=1` (NORMAL) fährt der Heizkreis nach dem am Kessel hinterlegten Uhrenprogramm.

### Beispiele

```
http://<SERVER>/loxone/set?syn=PR001&value=3    # Heizen an
http://<SERVER>/loxone/set?syn=PR001&value=1    # zurück auf Normal (Uhrenprogramm)
http://<SERVER>/loxone/set?syn=HK001&value=2    # Heizkreis 0 dauerhaft HEIZEN
http://<SERVER>/loxone/set?syn=HK001&value=0    # Heizkreis 0 AUS
```

---

## 5. Audit-Log – wer hat wann was geändert

Jede Änderung (egal ob aus Loxone, Web-App oder sonstiger API) wird protokolliert:

```bash
GET http://<SERVER>/api/audit?limit=100
```

```json
{
  "entries": [
    {
      "time": "2026-10-21T15:28:57+02:00",
      "who": "192.168.0.10",
      "via": "loxone",
      "action": "param",
      "target": "PR001",
      "value": "3",
      "result": "ok",
      "detail": "..."
    }
  ]
}
```

- `who` = Client-IP (bei Loxone die Miniserver-IP),
- `via` = `loxone` / `web` / `api`,
- `target`/`value` = Synonym und gesetzter Wert, `result` = `ok`/`error`.

Der Audit-Log wird dauerhaft in der SQLite-DB (`-db`, Tabelle `audit`) gespeichert und
ist im Web-UI unter dem Tab **Protokoll** sichtbar.

---

## 6. Wichtige Kanal-Schlüssel (Auszug)

Vollständige Liste live unter `http://<SERVER>/loxone`.

| Schlüssel | Bedeutung |
|-----------|-----------|
| `Aussentemperatur` | Außentemperatur °C |
| `Kesseltemperatur` | Kesseltemperatur °C |
| `Kesselsolltemp` | Kessel-Solltemperatur °C |
| `Leistung` | Kesselleistung % |
| `Pufferoben` / `Puffermitte` / `Pufferunten` | Pufferspeicher-Temperaturen °C |
| `Pufferladung` | Pufferladezustand % |
| `Warmwasser0` / `Warmwasser1` / `Warmwasser2` | WW-Speicher-Temperaturen °C |
| `PumpeWW0` / `PumpeWW1` / `PumpeWW2` | WW-Pumpen (früher `PWarmwasser0` …, siehe 2) |
| `VorlaufIst1` / `VorlaufSoll1` | Heizkreis 1 Vorlauf Ist/Soll °C |
| `VorlaufIst2` / `VorlaufSoll2` | Heizkreis 2 Vorlauf Ist/Soll °C |
| `RaumtempHK0` / `RaumtempHK1` / `RaumtempHK2` | Raumtemperaturen Heizkreise °C |
| `Heizkreis0` / `Heizkreis1` / `Heizkreis2` | Heizkreispumpe EIN(1)/AUS(0) |
| `Programm` / `ProgrammCode` | aktiver Betriebsmodus (Text / Code, siehe 2) |
| `Betrieb` / `BetriebCode` | Kesselzustand (Text / Code, siehe 2) |
| `ProgrammHK0` … / `ProgrammHK0Code` … | Heizkreis-Programme (Text / Code, siehe 2) |
| `Kesselfreigabe` | Kesselfreigabe |
| `Fuellstand` | Pellet-Füllstand % |
| `Stoerung0` / `Stoerung1` | Störungstext (leer = keine Störung) |
| `StoerungAktiv` / `StoerungCode` | Störung aktiv (1/0) / Fehlercode (0 keine, -1 ohne Code, siehe 2) |
| `Betriebszeit` / `Servicezeit` | Betriebs-/Servicestunden |
| `WaermeGesamt` / `PelletsGesamt` | laufende Zähler Wärme kWh / Pellets kg (siehe 2) |
| `StartsGesamt` / `LaufzeitGesamt` | laufende Zähler Brennerstarts / Laufzeit h (siehe 2) |
| `online` | 1 = letzter Poll erfolgreich und Daten nicht älter als `loxone.maxAgeSeconds` |
| `age` | Sekunden seit dem letzten erfolgreichen Poll (-1 = noch keiner) |
| `readonly` | 1 = Schreibschutz aktiv |

---

## 7. Fehlersuche

| Problem | Ursache / Lösung |
|---------|------------------|
| `ERR: Schreiben ist deaktiviert (allowWrite: false)` | In der Konfiguration `allowWrite: true` setzen. |
| `ERR: Schreibschutz aktiv` | Schreibschutz in der Web-App (⚙ → Sicherheit) deaktivieren. |
| `ERR: ... Parameter konnte nicht gespeichert werden!` | Ungültiger Wert/Synonym – Wertebereich prüfen (Tabellen oben). |
| Loxone liest keine Werte | Befehlserkennung muss den Schlüssel **inkl. `=`** enthalten (z. B. `Kesseltemperatur=`); Groß-/Kleinschreibung beachten. |
| Eingang liest den Wert eines anderen Kanals | Ältere Schlüssel endeten auf andere (`PWarmwasser0=` enthält `Warmwasser0=`). Neue Schlüssel aus `/loxone` übernehmen, siehe 2 „Eindeutige Schlüssel“. |
| UDP kommt nicht an | Port in `loxone.udp` und im Virtuellen UDP Eingang müssen gleich sein; Firewall prüfen. |
| Umlaute im Schlüssel | Schlüssel sind ASCII-gefaltet: `Außentemperatur` → `Aussentemperatur`, „Puffer oben" → `Pufferoben`. Immer die Schreibweise aus `/loxone` verwenden. |
