# E-Mail als Wissensquelle

Bewertung der Idee, E-Mail-Konten (Exchange, IMAP) als Quelle für den Index zu nutzen, sowie plattformspezifische Wege für Apple Mail und Outlook.

## Gesamturteil

Gute Idee, aber kein "Ordner", sondern eine neue Quellenart.

**Pro**
- Mail ist oft die wertvollste persönliche Wissensquelle und fehlt bei reinem Datei-RAG komplett.
- Extract, Chunk und Embed lassen sich wiederverwenden. Anhänge laufen durch die vorhandenen Parser.
- Für Nutzer leicht verständlich: Konto hinzufügen, fertig.

**Contra / Aufwand**
- **Auth** ist der größte Brocken.
  - Exchange Online braucht Microsoft Graph mit OAuth2. EWS und Basic Auth sind dort abgekündigt.
  - Gmail und O365 per IMAP brauchen OAuth oder ein App-Passwort.
  - Tokens gehören in den OS-Keychain, nicht in die Config.
- **Sync** unterscheidet sich von Dateien.
  - IMAP: UID + UIDVALIDITY. Graph: delta-Query.
  - Gelöschte oder verschobene Mails müssen aus dem Index verschwinden.
  - Rate-Limits und Offline-Fälle müssen behandelt werden.
- **Inhalt** ist unsauber: HTML zu Text, Signaturen, Quote-Ketten, Threads, Duplikate. Ohne Bereinigung leidet die Retrieval-Qualität.
- **Datenschutz** (siehe `dsgvo.md`): Mail enthält Daten Dritter. Gehen Chunks an eine Cloud-Embedding- oder LLM-API, wird das heikel. Lokale Modelle sind hier ein Pluspunkt.
- **Citations** müssen auf eine Mail zeigen (Betreff, Absender, Datum, ggf. Deep-Link), nicht auf einen Dateipfad.

## Empfehlung

1. Ein `Source`-Interface einführen (Filesystem, Mail). Mail als Ordner zu tarnen würde die Watcher- und Pfadlogik verbiegen.
2. MVP: IMAP, read-only, App-Passwort oder OAuth, ausgewählte Mailboxen, optional mit Zeitfenster.
3. Metadaten speichern und filterbar machen: Absender, Datum, Betreff, Thread-ID.
4. Graph für Exchange Online später und getrennt, da die Auth komplett anders ist.
5. Zwischenlösung: eml/mbox/PST-Export in einen normalen Ordner legen.

## macOS: Apple Mail mit On-Premise-Exchange

### Option A: `~/Library/Mail/V*/` einlesen (empfohlen)

Mail.app legt jede Nachricht als `.emlx` ab: eine Längenzeile, dann RFC822, dann ein plist-Trailer. Exchange-Konten liegen als `EWS-<UUID>/…/Messages/*.emlx`.

Vorteile:
- Kein Login, kein OAuth, kein NTLM oder Kerberos. Mail.app hat die Auth bereits gelöst.
- Funktioniert mit jedem Backend (Exchange on-prem, IMAP, iCloud).
- Vorhandener Watcher (fsnotify) deckt Neues und Gelöschtes ab.
- Daten bleiben lokal, gut für die DSGVO.

Nachteile:
- Benötigt **Full Disk Access**. Das ist eine Hürde für signierte Builds.
- Nur macOS.
- Undokumentiertes Format. Der Ordner heißt `V10`, `V11` usw. und ändert sich zwischen macOS-Versionen.
- `.partial.emlx` bedeutet: Teile der Nachricht (meist Anhänge) sind nicht geladen. Der Text ist in der Regel vorhanden (in einem Test mit rund 87.000 Mails bei 86 % der Partials) und wird indexiert. Ohne Text bleiben Betreff und Absender.
- Anhänge liegen bei Partials separat unter `Attachments/`.
- Kontonamen stehen nicht im Pfad, nur die UUID. Es braucht eine Zuordnung, z. B. aus der `Info.plist` im Account-Ordner.

Aufwand: ein `.emlx`-Parser (ca. 50 Zeilen plus `net/mail`) und ein Filter auf `.emlx`, danach läuft die bestehende Pipeline.

### Option B: Direkt zum Exchange-Server

On-prem heißt EWS (dort nicht abgekündigt) oder IMAP, falls vom Admin aktiviert (oft aus). Auth ist meist NTLM, Kerberos oder ADFS, in Go mühsam, und für EWS gibt es kaum gute Libs. Lohnt nur, wenn Windows und Linux mitversorgt werden sollen.

### Option C: Export

Mail.app: Postfach → Exportieren ergibt eine `.mbox`, die als Ordner indexiert wird. Nur ein Schnappschuss ohne Sync.

### Option D: AppleScript/JXA

Mail.app per `osascript` abfragen. Langsam und fragil, braucht aber nur die Automation-Berechtigung statt Full Disk Access. Nicht empfohlen.

## Windows: Outlook

Es gibt kein Gegenstück zu `.emlx`. Outlook speichert alles in einer proprietären OST/PST-Datei.

| Weg | Auth | Aufwand | Haken |
|---|---|---|---|
| **A. Outlook COM** (`Outlook.Application`, z. B. `go-ole`) | Keine eigene, Outlook hat sie schon | Mittel | Nur Classic Outlook, das "New Outlook" hat kein COM. Outlook muss installiert sein und ein Profil haben. Nur Windows |
| **B. EWS direkt** gegen On-Prem-Exchange | Windows-SSPI (NTLM/Kerberos) mit dem angemeldeten Nutzer, kein Passwort nötig | Hoch | Eigener EWS-Client nötig, Go-Libs sind dünn. Server muss EWS erlauben |
| **C. OST/PST direkt parsen** (libpff o. ä.) | Keine | Hoch | OST ist gesperrt, solange Outlook läuft, ggf. verschlüsselt. Kaum gepflegte Go-Libs. Nicht empfohlen |
| **D. PST-Export** als Ordner | Keine | Gering | Nur Schnappschuss ohne Sync. PST-Parser nötig |
| **E. Windows Search Index** (OLE DB) | Keine | Mittel | Nur Metadaten und Schnipsel, kein vollständiger Body. Für RAG ungeeignet |

### Details zu A (pragmatisch)
- Inkrementeller Sync über `Items.Restrict("[LastModificationTime] > ...")`. Stabile ID ist die `EntryID`.
- Gelöschte Mails erkennt man nur per Abgleich der ID-Menge, es gibt kein Delta-Feature.
- Benötigt einen STA-Thread. COM-Aufrufe sind langsam, vor allem bei großen Postfächern.
- Microsoft migriert Nutzer zu New Outlook. Classic ist ein Auslaufmodell.

### Details zu B (zukunftsfähig)
- Auf Windows ist SSPI der große Vorteil: Single Sign-on ohne gespeichertes Passwort.
- Derselbe Client wäre auch für macOS und Linux nutzbar, braucht dort aber Kerberos-Tickets oder ein Passwort im Keychain.

## Plattformübergreifende Entscheidung

- Nur macOS und Windows als Desktop-Targets: ein Reader pro Plattform ist am schnellsten (Apple Mail per `.emlx`, Classic Outlook per COM).
- Eine Codebasis für alle drei Plattformen: EWS ist der einzige Weg. Deutlich mehr Aufwand, dafür nur ein Backend.
- Vorschlag: `Source`-Interface zuerst mit Apple Mail bauen (am billigsten). Windows (COM oder EWS) entscheiden, wenn klar ist, wie viele Nutzer Classic Outlook einsetzen.

## Offene Fragen

- Rollt die Organisation New Outlook aus? Davon hängt ab, ob COM sinnvoll ist.
- Werden Mail-Chunks an Cloud-Dienste gesendet, oder bleibt alles lokal?
- Wie wird Full Disk Access für signierte macOS-Builds kommuniziert?
